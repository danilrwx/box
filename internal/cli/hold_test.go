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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	return m.keeperOf([]ssh.Kept{{Rel: rel, Size: size}}, idle)
}

func (m machine) keeperOf(kept []ssh.Kept, idle time.Duration) *exec.Cmd {
	argv := ssh.Keep(config.Machine{Destination: "server"}, "/home/d", kept, idle)

	cmd := exec.Command("sh", "-c", argv[len(argv)-1])
	cmd.Env = []string{"HOME=" + m.home, "XDG_RUNTIME_DIR=" + m.memory, "PATH=" + os.Getenv("PATH")}

	return cmd
}

// starts makes keepers one after another, as hold asks for them.
func (m machine) starts(rel string, size int, idle time.Duration) func(context.Context) *exec.Cmd {
	return func(context.Context) *exec.Cmd { return m.keeper(rel, size, idle) }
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

	release, _, err := hold(m.starts(".config/app/to ken", len(content), 30*time.Second), [][]byte{[]byte(content)}, time.Hour)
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

	release, _, err := hold(m.starts(".netrc", 1, time.Second), [][]byte{[]byte("x")}, time.Hour)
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

// The computer slept and the machine let the secret go. Awake again, box puts
// it back without being asked.
func TestASecretComesBackAfterTheSilence(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".netrc")

	// A beat far longer than the idle time: every beat finds the keeper gone.
	release, _, err := hold(m.starts(".netrc", 3, time.Second), [][]byte{[]byte("one")}, 2500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	gone, back := false, false

	for range 600 {
		_, err := os.Lstat(path)

		switch {
		case !gone && os.IsNotExist(err):
			gone = true
		case gone && err == nil:
			back = true
		}

		if back {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	if !gone || !back {
		t.Fatalf("gone %v, back %v", gone, back)
	}

	if got, _ := os.ReadFile(path); string(got) != "one" {
		t.Errorf("what came back is %q", got)
	}

	release()

	if _, err := os.Lstat(path); !os.IsNotExist(err) || len(m.held(t)) != 0 {
		t.Errorf("released, and the secret is still there")
	}
}

// A target may say to keep what it holds through a silence: then only the end
// of the session removes it.
func TestASecretIsKeptThroughTheSilenceWhenAskedTo(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".netrc")

	release, _, err := hold(m.starts(".netrc", 1, 0), [][]byte{[]byte("x")}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(1500 * time.Millisecond)

	if _, err := os.Lstat(path); err != nil {
		t.Errorf("silence removed it: %v", err)
	}

	release()

	if _, err := os.Lstat(path); !os.IsNotExist(err) || len(m.held(t)) != 0 {
		t.Errorf("released, and the secret is still there")
	}
}

// And while we keep talking it stays, well past the idle time.
func TestASecretStaysWhileTheLineIsAlive(t *testing.T) {
	m := newMachine(t)

	release, _, err := hold(m.starts(".netrc", 1, time.Second), [][]byte{[]byte("x")}, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}

	defer release()

	time.Sleep(1500 * time.Millisecond)

	if _, err := os.Lstat(filepath.Join(m.home, ".netrc")); err != nil {
		t.Errorf("the secret went while the line was alive: %v", err)
	}
}

// One keeper holds everything a session brought. A real file at one of the
// paths is not replaced: that one is refused, by its number, and the others
// are held all the same.
func TestOneKeeperHoldsThemAllAndRefusesARealFile(t *testing.T) {
	m := newMachine(t)
	own := filepath.Join(m.home, ".netrc")

	if err := os.WriteFile(own, []byte("the machine's own"), 0o600); err != nil {
		t.Fatal(err)
	}

	kept := []ssh.Kept{{Rel: ".config/a b/first", Size: 5}, {Rel: ".netrc", Size: 7}, {Rel: ".local/state/box/env", Size: 0}, {Rel: "last", Size: 6}}
	contents := [][]byte{[]byte("one\n\x00"), []byte("refused"), nil, []byte("three\n")}

	start := func(context.Context) *exec.Cmd { return m.keeperOf(kept, 30*time.Second) }

	release, refused, err := hold(start, contents, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(refused, []int{1}) {
		t.Errorf("refused %v", refused)
	}

	for i, want := range []string{"one\n\x00", "the machine's own", "", "three\n"} {
		if got, err := os.ReadFile(filepath.Join(m.home, kept[i].Rel)); err != nil || string(got) != want {
			t.Errorf("%s reads as %q, %v", kept[i].Rel, got, err)
		}
	}

	if held := m.held(t); len(held) != 3 {
		t.Errorf("memory holds %q", held)
	}

	release()

	for _, i := range []int{0, 2, 3} {
		if _, err := os.Lstat(filepath.Join(m.home, kept[i].Rel)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", kept[i].Rel, err)
		}
	}

	if got, _ := os.ReadFile(own); string(got) != "the machine's own" || len(m.held(t)) != 0 {
		t.Errorf("the file is now %q, memory holds %q", got, m.held(t))
	}
}

// Two sessions hold the same secret: the first to leave must not take it from
// the second.
func TestTheLaterSessionKeepsThePath(t *testing.T) {
	m := newMachine(t)
	path := filepath.Join(m.home, ".netrc")

	first, _, err := hold(m.starts(".netrc", 3, 30*time.Second), [][]byte{[]byte("one")}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	second, _, err := hold(m.starts(".netrc", 3, 30*time.Second), [][]byte{[]byte("two")}, time.Hour)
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
