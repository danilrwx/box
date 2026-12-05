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
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/notify"
)

// The machine is a second home right here: what ssh would run there is run by
// a shell with that home, so the commands are the real ones.
func TestTheSharedFolderIsTheSameOnBothSides(t *testing.T) {
	if out, err := exec.Command("find", os.TempDir(), "-maxdepth", "0", "-printf", "ok").Output(); err != nil || string(out) != "ok" {
		t.Skip("the machine's side needs GNU find")
	}

	here, machineHome := t.TempDir(), t.TempDir()

	there := func(argv []string, stdin []byte) ([]byte, error) {
		cmd := exec.Command("sh", "-c", argv[len(argv)-1])
		cmd.Env = []string{"HOME=" + machineHome, "PATH=" + os.Getenv("PATH")}
		cmd.Stdin = bytes.NewReader(stdin)

		return cmd.Output()
	}

	var said []string

	app := &App{
		Getenv: func(key string) string { return map[string]string{"HOME": here}[key] },
		Output: func(argv []string) ([]byte, error) { return there(argv, nil) },
		Push: func(argv []string, content []byte) error {
			_, err := there(argv, content)

			return err
		},
		Show:      func(target string, notice notify.Notice) { said = append(said, target+": "+notice.Title) },
		SyncEvery: time.Second,
	}

	machine := config.Machine{Name: "vm", Destination: "vm", Share: &config.SyncFile{Here: "exchange", There: "from the host/exchange"}}
	pair := app.sharer(machine)

	mine := filepath.Join(here, "exchange")
	theirs := filepath.Join(machineHome, "from the host/exchange")

	write := func(path, text string) {
		t.Helper()

		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	read := func(path string) string {
		text, err := os.ReadFile(path)
		if err != nil {
			return "<" + err.Error() + ">"
		}

		return string(text)
	}

	round := func() {
		t.Helper()

		if err := pair.Round(); err != nil {
			t.Fatal(err)
		}
	}

	// Neither folder is there yet: both are made.
	round()

	write(filepath.Join(mine, "it's a file.txt"), "from here\n\x00binary too")
	write(filepath.Join(theirs, "logs/deep/build log.txt"), "from there")
	round()

	if got := read(filepath.Join(theirs, "it's a file.txt")); got != "from here\n\x00binary too" {
		t.Errorf("on the machine: %q", got)
	}

	if got := read(filepath.Join(mine, "logs/deep/build log.txt")); got != "from there" {
		t.Errorf("here: %q", got)
	}

	if info, err := os.Stat(filepath.Join(theirs, "it's a file.txt")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the machine's copy is not private: %v", err)
	}

	// Removed here: gone from the machine, and the folders it left empty with it.
	if err := os.Remove(filepath.Join(mine, "logs/deep/build log.txt")); err != nil {
		t.Fatal(err)
	}

	round()

	if _, err := os.Stat(filepath.Join(theirs, "logs")); err == nil {
		t.Error("the machine kept an empty folder")
	}

	if _, err := os.Stat(theirs); err != nil {
		t.Error("the machine's folder itself went")
	}

	// A second look changes nothing and says nothing.
	round()

	if len(said) != 0 {
		t.Errorf("said %q", said)
	}

	// The machine is asked more rarely where each look is a connection of its own.
	if app.shareEvery(machine) != 5*time.Second || app.shareEvery(config.Machine{Multiplex: true}) != time.Second {
		t.Error("how often the machine is asked")
	}
}
