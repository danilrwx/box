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
	"os/exec"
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
			config.Machine{Destination: "xeon", Multiplex: true, SSHArgs: []string{"-A"}, Dir: "~/w"},
			"work",
			[]string{
				"-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box-%C", "-o", "ControlPersist=10m",
				"-A", "-t", "xeon", `exec tmux new-session -A -s 'work' -c "$HOME"/'w'`,
			},
		},
		{
			"Lima keeps its own connection; its config is found from the home",
			config.Machine{Destination: "lima-default", SSHArgs: []string{"-F", "~/.lima/default/ssh.config"}},
			"api",
			[]string{"-F", "/home/d/.lima/default/ssh.config", "-t", "lima-default", "exec tmux new-session -A -s 'api'"},
		},
		{
			"no session is a login shell",
			config.Machine{Destination: "cloud@dev.danil"},
			"",
			[]string{"-t", "cloud@dev.danil"},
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

// The shell on the other side must see exactly the words we meant.
func TestQuoteSurvivesAShell(t *testing.T) {
	for _, word := range []string{"plain", "two words", "it's", `a"b$HOME;rm -rf /`, "", "ёж\tтаб"} {
		out, err := exec.Command("sh", "-c", "printf %s "+ssh.Quote(word)).Output()
		if err != nil {
			t.Fatal(err)
		}

		if string(out) != word {
			t.Errorf("Quote(%q) reached the shell as %q", word, out)
		}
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
