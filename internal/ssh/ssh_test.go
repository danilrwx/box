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

package ssh_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

func TestAttach(t *testing.T) {
	tests := []struct {
		name    string
		machine config.Machine
		session string
		want    []string
	}{
		{
			"a host: one shared connection and the tmux session",
			config.Machine{Name: "home", Destination: "server", Multiplex: true, SSHArgs: []string{"-A"}, Dir: "~/w"},
			"work",
			[]string{
				"ssh", "-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box-home-%C", "-o", "ControlPersist=10m",
				"-A", "-t", "server", `exec tmux new-session -A -s 'work' -c "$HOME"/'w'`,
			},
		},
		{
			"Lima keeps its own connection; its config is found from the home",
			config.Machine{Destination: "lima-default", SSHArgs: []string{"-F", "~/.lima/default/ssh.config"}},
			"api",
			[]string{"ssh", "-F", "/home/d/.lima/default/ssh.config", "-t", "lima-default", "exec tmux new-session -A -s 'api'"},
		},
		{
			"no session is a login shell",
			config.Machine{Destination: "cloud@dev.team"},
			"",
			[]string{"ssh", "-t", "cloud@dev.team"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ssh.Attach(tt.machine, "/home/d", tt.session); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestTmuxCommandDir(t *testing.T) {
	tests := map[string]string{
		"":          "exec tmux new-session -A -s 'work'",
		"~":         `exec tmux new-session -A -s 'work' -c "$HOME"`,
		"~/my code": `exec tmux new-session -A -s 'work' -c "$HOME"/'my code'`,
		"/srv/app":  "exec tmux new-session -A -s 'work' -c '/srv/app'",
	}

	for dir, want := range tests {
		if got := ssh.TmuxCommand("work", dir); got != want {
			t.Errorf("dir %q: %s", dir, got)
		}
	}

	// And the shell turns the home form into a path under its own home.
	script := "set -- " + strings.TrimPrefix(ssh.TmuxCommand("work", "~/my code"), "exec tmux ") + `; printf %s "$6"`

	cmd := exec.Command("sh", "-c", script)
	cmd.Env = []string{"HOME=/remote/home"}

	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	if string(out) != "/remote/home/my code" {
		t.Errorf("the directory reached tmux as %q", out)
	}
}

// What Write asks the machine to run must leave exactly the file, whole.
func TestWriteReplacesTheFile(t *testing.T) {
	home := t.TempDir()
	argv := ssh.Write(config.Machine{Destination: "server"}, "/home/d", ".ssh/my hosts/flint_config")

	if !reflect.DeepEqual(argv[:2], []string{"ssh", "server"}) || len(argv) != 3 {
		t.Fatalf("argv = %q", argv)
	}

	for _, content := range []string{"first\n", "second, shorter"} {
		cmd := exec.Command("sh", "-c", argv[2])
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		cmd.Stdin = strings.NewReader(content)

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}

		dir := filepath.Join(home, ".ssh", "my hosts")

		got, err := os.ReadFile(filepath.Join(dir, "flint_config"))
		if err != nil || string(got) != content {
			t.Fatalf("the file is %q, %v", got, err)
		}

		entries, _ := os.ReadDir(dir)
		if info, _ := os.Stat(dir); len(entries) != 1 || info.Mode().Perm() != 0o700 {
			t.Errorf("the directory has %d entries, mode %v", len(entries), info.Mode().Perm())
		}

		if info, _ := os.Stat(filepath.Join(dir, "flint_config")); info.Mode().Perm() != 0o600 {
			t.Errorf("the file has mode %v", info.Mode().Perm())
		}
	}
}

func TestShellInADirectory(t *testing.T) {
	got := ssh.Attach(config.Machine{Destination: "server", Dir: "~/w"}, "/home/d", "")

	want := []string{"ssh", "-t", "server", `cd "$HOME"/'w' && exec "${SHELL:-sh}" -l`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Attach = %q", got)
	}
}
