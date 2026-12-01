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

package cli_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/cli"
)

const targets = `
default: vm

targets:
  vm:
    type: lima
  server:
    dir: ~/w
  plain:
    host: plain.example.com
    tmux: false
`

// world is a box whose ssh and shell only write down what they were asked.
type world struct {
	app      *cli.App
	out, err bytes.Buffer
	ssh      [][]string
	local    []string
	copy     func([]byte) bool

	mu     sync.Mutex
	files  map[string]string // this computer's files, by path
	pushed []string          // "path on the machine = content", in order
	during func()            // runs while the session is open
	events []string          // secrets held and released, and the session, in order
}

func newWorld(t *testing.T, configuration string) *world {
	t.Helper()

	dir := t.TempDir()
	env := map[string]string{"HOME": "/home/d", "BOX_CONFIG": filepath.Join(dir, "config.yaml"), "DISPLAY": ":0"}

	if configuration != "" {
		if err := os.WriteFile(env["BOX_CONFIG"], []byte(configuration), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	w := &world{}
	w.app = &cli.App{
		Stdout:   &w.out,
		Stderr:   &w.err,
		Getenv:   func(key string) string { return env[key] },
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		GOOS:     "linux",
		Attach: func(argv []string, onCopy func([]byte) bool) (int, error) {
			w.ssh = append(w.ssh, argv)
			w.copy = onCopy
			w.events = append(w.events, "session")

			if w.during != nil {
				w.during()
			}

			return 0, nil
		},
		Push: func(argv []string, content []byte) error {
			w.mu.Lock()
			defer w.mu.Unlock()

			command := argv[len(argv)-1]
			w.pushed = append(w.pushed, command[strings.LastIndex(command, " ")+1:]+" = "+string(content))

			return nil
		},
		ReadFile: func(path string) ([]byte, error) {
			w.mu.Lock()
			defer w.mu.Unlock()

			content, ok := w.files[path]
			if !ok {
				return nil, fs.ErrNotExist
			}

			return []byte(content), nil
		},
		SyncEvery: time.Millisecond,
		Secret: func(command string) ([]byte, error) {
			if command == "fail" {
				return nil, errors.New("the store is locked")
			}

			return []byte("<" + command + ">"), nil
		},
		Hold: func(argv []string, content []byte) (func(), error) {
			command := argv[len(argv)-1]
			// The keeper script travels quoted as one word; undo that for reading.
			command = strings.ReplaceAll(command, `'\''`, "'")
			path := command[strings.Index(command, "link=")+5 : strings.Index(command, " size=")]

			w.events = append(w.events, "hold "+path+" = "+string(content))

			return func() { w.events = append(w.events, "release "+path) }, nil
		},
		Local: func(line string) error {
			w.local = append(w.local, line)

			return nil
		},
	}

	return w
}

func TestSession(t *testing.T) {
	control := []string{"-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box-%C", "-o", "ControlPersist=10m"}
	with := func(rest ...string) []string { return append(append([]string{}, control...), rest...) }

	tests := []struct {
		name  string
		args  []string
		ssh   []string
		local []string
	}{
		{
			"bare box is the default target, brought up first", nil,
			[]string{"-F", "/home/d/.lima/default/ssh.config", "-t", "lima-default", "exec tmux new-session -A -s 'work'"},
			[]string{"limactl list --format '{{.Status}}' default | grep -qx Running || limactl start default"},
		},
		{
			"a target",
			[]string{"server"},
			with("-t", "server", `exec tmux new-session -A -s 'work' -c "$HOME"/'w'`), nil,
		},
		{
			"a named session",
			[]string{"server", "api"},
			with("-t", "server", `exec tmux new-session -A -s 'api' -c "$HOME"/'w'`), nil,
		},
		{
			"a host that is only in ~/.ssh/config",
			[]string{"build"},
			with("-t", "build", "exec tmux new-session -A -s 'work'"), nil,
		},
		{"a login shell", []string{"plain"}, with("-t", "plain.example.com"), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, targets)

			if code := w.app.Run(tt.args); code != 0 {
				t.Fatalf("exit %d: %s", code, w.err.String())
			}

			if len(w.ssh) != 1 || !reflect.DeepEqual(w.ssh[0], tt.ssh) {
				t.Errorf("ssh\n got %q\nwant %q", w.ssh, tt.ssh)
			}

			if !reflect.DeepEqual(w.local, tt.local) {
				t.Errorf("local %q, want %q", w.local, tt.local)
			}
		})
	}
}

func TestSessionWithoutAConfiguration(t *testing.T) {
	w := newWorld(t, "")

	if code := w.app.Run([]string{"server"}); code != 0 || len(w.ssh) != 1 {
		t.Fatalf("box HOST with no configuration: exit %d, %s", code, w.err.String())
	}

	w = newWorld(t, "")

	if code := w.app.Run(nil); code != 1 || !strings.Contains(w.err.String(), "box HOST") || len(w.ssh) != 0 {
		t.Errorf("bare box with no configuration: exit %d, %q", code, w.err.String())
	}
}

func TestRefusals(t *testing.T) {
	tests := []struct {
		name          string
		configuration string
		args          []string
		problem       string
	}{
		{"a broken configuration", "targets: {a: {hots: 1}}", []string{"a"}, "field hots not found"},
		{"a session where there is no tmux", targets, []string{"plain", "api"}, "tmux: false"},
		{"a session name for the shell to chew on", targets, []string{"server", "a;b"}, "session"},
		{"an option box does not have", targets, []string{"-oProxyCommand=x"}, "flag provided but not defined"},
		{"an option smuggled in as a target", targets, []string{"--", "-oProxyCommand=x"}, "no target"},
		{"too many words", targets, []string{"server", "a", "b"}, "usage"},
		{"up without a target", targets, []string{"up"}, "usage"},
		{"down where nothing stops it", targets, []string{"down", "server"}, "set start and stop"},
		{"ls with an argument", targets, []string{"ls", "x"}, "no arguments"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.configuration)

			if code := w.app.Run(tt.args); code != 1 {
				t.Fatalf("exit %d", code)
			}

			if !strings.Contains(w.err.String(), tt.problem) || !strings.HasPrefix(w.err.String(), "box: ") {
				t.Errorf("stderr %q does not mention %q", w.err.String(), tt.problem)
			}

			if len(w.ssh)+len(w.local) != 0 {
				t.Errorf("something ran: %q %q", w.ssh, w.local)
			}
		})
	}
}

func TestPower(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"down", "vm"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if code := w.app.Run([]string{"up", "vm"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{
		"limactl stop default",
		"limactl list --format '{{.Status}}' default | grep -qx Running || limactl start default",
	}
	if !reflect.DeepEqual(w.local, want) || len(w.ssh) != 0 {
		t.Errorf("local %q, ssh %q", w.local, w.ssh)
	}
}

func TestList(t *testing.T) {
	// "list" is what a hand types first; it must not go looking for a host.
	alias := newWorld(t, targets)
	if code := alias.app.Run([]string{"list"}); code != 0 || len(alias.ssh) != 0 {
		t.Fatalf("box list: exit %d, ssh %q", code, alias.ssh)
	}

	w := newWorld(t, targets)

	if code := w.app.Run([]string{"ls"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if alias.out.String() != w.out.String() {
		t.Errorf("list and ls differ")
	}

	want := strings.Join([]string{
		"  TARGET  TYPE  MACHINE",
		"  plain   ssh   host plain.example.com",
		"  server  ssh   host server",
		"* vm      lima  Lima instance default",
		"",
	}, "\n")
	if w.out.String() != want {
		t.Errorf("ls printed\n%s\nwant\n%s", w.out.String(), want)
	}
}

func TestHelpAndVersionNeedNoConfiguration(t *testing.T) {
	for _, arg := range []string{"help", "--help", "-h", "version"} {
		w := newWorld(t, "this: [is not: a configuration")

		if code := w.app.Run([]string{arg}); code != 0 || !strings.Contains(w.out.String(), "box") {
			t.Errorf("box %s: exit %d, %q %q", arg, code, w.out.String(), w.err.String())
		}
	}
}

// Without a clipboard on this computer the request must stay in the stream,
// for a terminal that may take it.
func TestCopyIsDeclinedWithoutAClipboard(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if w.copy([]byte("text")) {
		t.Error("the text was claimed with nowhere to put it")
	}
}

func TestCompletionOffersTheTargets(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"up", "--generate-shell-completion"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if w.out.String() != "plain\nserver\nvm\n" {
		t.Errorf("completion offered %q", w.out.String())
	}

	w = newWorld(t, targets)

	if code := w.app.Run([]string{"--generate-shell-completion"}); code != 0 {
		t.Fatal(w.err.String())
	}

	for _, want := range []string{"ls", "server"} {
		if !strings.Contains(w.out.String(), want) {
			t.Errorf("completion has no %q: %q", want, w.out.String())
		}
	}
}

// What is made on this computer and needed on the machine: sent when the
// session opens, and again when it changes while the session is open.
func TestSyncKeepsTheFilesInStep(t *testing.T) {
	w := newWorld(t, "targets: {server: {sync: [{~/.ssh/hosts: ~/.ssh/config.d/hosts}, ~/.ssh/id-cert.pub, ~/.ssh/later]}}")
	w.files = map[string]string{"/home/d/.ssh/hosts": "one", "/home/d/.ssh/id-cert.pub": "cert 1"}

	pushed := func() []string {
		w.mu.Lock()
		defer w.mu.Unlock()

		return append([]string{}, w.pushed...)
	}

	w.during = func() {
		// The session is open with both files already there.
		if got := pushed(); len(got) != 2 {
			t.Errorf("before the session: %q", got)
		}

		// An hour later the certificate is signed again, and a file appears.
		w.mu.Lock()
		w.files["/home/d/.ssh/id-cert.pub"] = "cert 2"
		w.files["/home/d/.ssh/later"] = "new"
		w.mu.Unlock()

		for range 500 {
			if len(pushed()) == 4 {
				break
			}

			time.Sleep(time.Millisecond)
		}
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	got := pushed()
	sort.Strings(got[2:])

	want := []string{
		`"$HOME"/'.ssh/config.d/hosts' = one`,
		`"$HOME"/'.ssh/id-cert.pub' = cert 1`,
		`"$HOME"/'.ssh/id-cert.pub' = cert 2`,
		`"$HOME"/'.ssh/later' = new`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pushed\n got %q\nwant %q", got, want)
	}
}

// A secret is asked for on this computer, held on the machine for the session
// and let go after it. One that cannot be had is said so, and the session
// still opens.
func TestSecretsAreHeldForTheSession(t *testing.T) {
	w := newWorld(t, "targets:\n  server:\n    secrets:\n      ~/.netrc: pass show netrc\n      ~/.config/gh/token: fail\n      ~/.aws/key: gopass show aws")

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{
		`hold "$HOME"/'.aws/key' = <gopass show aws>`,
		`hold "$HOME"/'.netrc' = <pass show netrc>`,
		"session",
		`release "$HOME"/'.netrc'`,
		`release "$HOME"/'.aws/key'`,
	}
	if !reflect.DeepEqual(w.events, want) {
		t.Errorf("events\n got %q\nwant %q", w.events, want)
	}

	if got := w.err.String(); got != "box: secret ~/.config/gh/token: the store is locked\n" {
		t.Errorf("stderr %q", got)
	}
}
