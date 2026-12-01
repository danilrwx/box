// Copyright 2026 Daniil Antoshin
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

// machine is a home and a runtime directory that stand for the other side: the
// keeper runs right here, the way ssh would run it there.
type machine struct {
	home, memory string
}

func newMachine(t *testing.T) machine {
	t.Helper()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("the keeper needs bash")
	}

	return machine{home: t.TempDir(), memory: t.TempDir()}
}

func (m machine) keeper(rel string, size int, idle time.Duration) *exec.Cmd {
	argv := ssh.Keep(config.Machine{Destination: "server"}, "/home/d", rel, size, idle)

	cmd := exec.Command("sh", "-c", argv[len(argv)-1])
	cmd.Env = []string{"HOME=" + m.home, "XDG_RUNTIME_DIR=" + m.memory, "PATH=" + os.Getenv("PATH")}

	return cmd
}

// held lists what is in memory on the machine.
func (m machine) held(t *testing.T) []string {
	t.Helper()

	names, err := filepath.Glob(filepath.Join(m.memory, "box", "*"))
	if err != nil {
		t.Fatal(err)
	}

	return names
}

func TestASecretLivesWhileItIsHeld(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".config", "app", "to ken")
	content := "s3cret\nwith a second line\n"

	release, err := hold(m.keeper(".config/app/to ken", len(content), 30*time.Second), []byte(content), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// A program reads it at the path it expects; the bytes are in memory, private.
	got, err := os.ReadFile(path)
	if err != nil || string(got) != content {
		t.Fatalf("the secret reads as %q, %v", got, err)
	}

	target, err := os.Readlink(path)
	if err != nil || !strings.HasPrefix(target, m.memory) {
		t.Fatalf("the path leads to %q, %v", target, err)
	}

	if info, _ := os.Stat(target); info.Mode().Perm() != 0o600 {
		t.Errorf("the secret has mode %v", info.Mode().Perm())
	}

	release()

	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the path is still there: %v", err)
	}

	if left := m.held(t); len(left) != 0 {
		t.Errorf("left in memory: %q", left)
	}
}

// A connection that died says nothing; the keeper must not wait for it forever.
func TestASecretGoesWhenTheLineIsSilent(t *testing.T) {
	m := newMachine(t)

	release, err := hold(m.keeper(".netrc", 1, time.Second), []byte("x"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	defer release()

	path := filepath.Join(m.home, ".netrc")
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}

	for range 300 {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	if _, err := os.Lstat(path); !os.IsNotExist(err) || len(m.held(t)) != 0 {
		t.Errorf("a second of silence and the secret is still there")
	}
}

// And while we keep talking it stays, well past the idle time.
func TestASecretStaysWhileTheLineIsAlive(t *testing.T) {
	m := newMachine(t)

	release, err := hold(m.keeper(".netrc", 1, time.Second), []byte("x"), 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	defer release()

	time.Sleep(1500 * time.Millisecond)

	if _, err := os.Lstat(filepath.Join(m.home, ".netrc")); err != nil {
		t.Errorf("the secret went while the line was alive: %v", err)
	}
}

func TestARealFileIsNotReplaced(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".netrc")

	if err := os.WriteFile(path, []byte("the machine's own"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := hold(m.keeper(".netrc", 1, time.Second), []byte("x"), time.Hour)
	if err == nil || !strings.Contains(err.Error(), "will not replace") {
		t.Fatalf("hold = %v", err)
	}

	if got, _ := os.ReadFile(path); string(got) != "the machine's own" || len(m.held(t)) != 0 {
		t.Errorf("the file is now %q, memory holds %q", got, m.held(t))
	}
}

// Two sessions hold the same secret: the first to leave must not take it from
// the second.
func TestTheLaterSessionKeepsThePath(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".netrc")

	first, err := hold(m.keeper(".netrc", 3, 30*time.Second), []byte("one"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	second, err := hold(m.keeper(".netrc", 3, 30*time.Second), []byte("two"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	first()

	if got, err := os.ReadFile(path); err != nil || string(got) != "two" {
		t.Errorf("after the first left the secret reads as %q, %v", got, err)
	}

	second()

	if _, err := os.Lstat(path); !os.IsNotExist(err) || len(m.held(t)) != 0 {
		t.Errorf("after both left: %v, %q", err, m.held(t))
	}
}

func TestSecretRunsTheCommand(t *testing.T) {
	if got, err := secret("printf 'tok\\n'"); err != nil || string(got) != "tok\n" {
		t.Errorf("secret = %q, %v", got, err)
	}

	for _, command := range []string{"exit 3", "true"} {
		if _, err := secret(command); err == nil {
			t.Errorf("%q gave a secret", command)
		}
	}
}
