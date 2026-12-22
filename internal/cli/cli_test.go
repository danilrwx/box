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
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/cli"
	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/env"
	"github.com/danilrwx/box/internal/notify"
	"github.com/danilrwx/box/internal/paste"
	"github.com/danilrwx/box/internal/ssh"
)

const fallback = `if [ -n "${TERM:-}" ] && command -v infocmp >/dev/null 2>&1 && ! infocmp "$TERM" >/dev/null 2>&1 && infocmp xterm-256color >/dev/null 2>&1; then export TERM=xterm-256color; fi
`

const targets = `
default: vm

targets:
  vm:
    type: lima
  server:
    dir: ~/w
  plain:
    host: plain.example.com
    multiplexer: none
`

// auto is the session line when the target names no multiplexer: tmux where the
// machine has it, a login shell where it does not.
func auto(dir, session string) string {
	return fallback + ssh.SessionCommand(config.Machine{Multiplexer: config.Auto, Dir: dir}, session)
}

// control is how every ssh to a target begins: its own kept connection.
func control(target string) []string {
	return []string{
		"ssh", "-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box+" + target + "-%C", "-o", "ControlPersist=10m",
	}
}

// world is a box whose ssh and shell only write down what they were asked.
type world struct {
	// idle is the silence each keeper was told to bear, in seconds.
	idle     []string
	app      *cli.App
	out, err bytes.Buffer
	ssh      [][]string
	copy     func([]byte) bool
	typed    func(io.Writer) io.Writer // what stands between the keyboard and the session

	mu     sync.Mutex
	files  map[string]string // this computer's files, by path
	pushed []string          // "path on the machine = content", in order
	during func()            // runs while the session is open
	events []string          // secrets held and released, and the session, in order

	probes  []string // what was asked of ssh for its exit code
	reached []string // the machines a connection was opened to
	riding  []bool   // whether each keeper was told to ride that connection
	// unreachable is what opening a connection answers.
	unreachable error
	answers     map[string]bool   // which of those succeed, by a word in the question
	asked       []string          // prompts shown for a password
	env         map[string]string // what ssh would inherit
	made        []string          // directories made on this computer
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

	w := &world{answers: map[string]bool{}, env: map[string]string{}}
	w.app = &cli.App{
		Exe: "/opt/box",
		Paste: func(argv []string, _ paste.Clipboard, _ func([]byte) bool) (func(), error) {
			w.events = append(w.events, "images on "+argv[len(argv)-2])

			return func() { w.events = append(w.events, "images off") }, nil
		},
		Notify: func(argv []string, home notify.Home) (func(), error) {
			w.events = append(w.events, "notifications on "+argv[len(argv)-2])

			if home.Show != nil {
				home.Show(notify.Notice{Urgency: "normal", App: "make", Title: "done"})
			}

			if home.Open != nil {
				home.Open("https://example.org/")
			}

			if home.File != nil {
				home.File("photo.jpg", strings.NewReader("pixels"))
			}

			return func() { w.events = append(w.events, "notifications off") }, nil
		},
		Mkdir: func(path string) error {
			w.made = append(w.made, path)

			return nil
		},
		Probe: func(argv []string) error {
			question := strings.Join(argv, " ")
			w.probes = append(w.probes, question)

			for word, yes := range w.answers {
				if yes && strings.Contains(question, word) {
					return nil
				}
			}

			return errors.New("no")
		},
		Password: func(prompt string) ([]byte, error) {
			w.asked = append(w.asked, prompt)

			return []byte("typed"), nil
		},
		Setenv: func(key, value string) error {
			w.env[key] = value

			return nil
		},
		Stdout:   &w.out,
		Stderr:   &w.err,
		Getenv:   func(key string) string { return env[key] },
		LookPath: func(string) (string, error) { return "", errors.New("not installed") },
		GOOS:     "linux",
		Attach: func(argv []string, onCopy func([]byte) bool, input func(io.Writer) io.Writer) (int, error) {
			w.ssh = append(w.ssh, argv)
			w.copy = onCopy
			w.typed = input
			w.events = append(w.events, "session with password "+strconv.Quote(w.env["BOX_SUDO_PASSWORD"]))

			if w.during != nil {
				w.during()
			}

			return 0, nil
		},
		Push: func(argv []string, content []byte) ([]byte, error) {
			w.mu.Lock()
			defer w.mu.Unlock()

			command := argv[len(argv)-1]
			w.pushed = append(w.pushed, command[strings.LastIndex(command, " ")+1:]+" = "+string(content))

			return nil, nil
		},
		WriteFile: func(path string, content []byte) error { return os.WriteFile(path, content, 0o600) },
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
			switch command {
			case "fail":
				return nil, errors.New("the store is locked")
			case "two lines":
				return []byte("first\nsecond\n"), nil
			}

			return []byte("<" + command + ">"), nil
		},
		Hold: func(argv []string, contents [][]byte) (func(), []int, error) {
			command := argv[len(argv)-1]
			// The keeper script travels quoted as one word; undo that for reading.
			command = strings.ReplaceAll(command, `'\''`, "'")
			links := regexp.MustCompile(`(?m)^links=\((.*)\)$`).FindStringSubmatch(command)[1]
			// One word each, as the shell would read them: none of these has a space.
			paths := strings.Fields(links)

			var refused []int

			for i, path := range paths {
				if strings.Contains(path, "taken") {
					refused = append(refused, i)

					continue
				}

				w.events = append(w.events, "hold "+path+" = "+string(contents[i]))
			}

			w.idle = append(w.idle, regexp.MustCompile(`(?m)^idle=(\d+)$`).FindStringSubmatch(command)[1])
			w.riding = append(w.riding, slices.Contains(argv, "IdentityAgent=none"))

			return func() {
				for i := len(paths) - 1; i >= 0; i-- {
					if !slices.Contains(refused, i) {
						w.events = append(w.events, "release "+paths[i])
					}
				}
			}, refused, nil
		},
		Reach: func(check, open []string) error {
			w.reached = append(w.reached, open[len(open)-2])

			return w.unreachable
		},
	}

	return w
}

func TestSession(t *testing.T) {
	with := func(target string, rest ...string) []string { return append(append(control(target), "-a"), rest...) }

	tests := []struct {
		name string
		args []string
		ssh  []string
	}{
		{
			// Only led to: bringing a VM up is its own tool's business.
			"bare box is the default target", nil,
			append(control("vm"), "-F", "/home/d/.lima/default/ssh.config", "-a", "-t", "lima-default", auto("", "work")),
		},
		{
			"a target",
			[]string{"server"},
			with("server", "-t", "server", auto("~/w", "work")),
		},
		{
			"a named session",
			[]string{"server", "api"},
			with("server", "-t", "server", auto("~/w", "api")),
		},
		{
			"a host that is only in ~/.ssh/config",
			[]string{"build"},
			with("build", "-t", "build", auto("", "work")),
		},
		{"a login shell", []string{"plain"}, with("plain", "-t", "plain.example.com")},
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
		{"a broken configuration", "targets: {a: {hots: 1}}", []string{"a"}, `unknown key "hots"`},
		{"a session where there is nothing to hold one", targets, []string{"plain", "api"}, "no sessions to name"},
		{"a session name for the shell to chew on", targets, []string{"server", "a;b"}, "session"},
		{"an option box does not have", targets, []string{"-oProxyCommand=x"}, "flag provided but not defined"},
		{"an option smuggled in as a target", targets, []string{"--", "-oProxyCommand=x"}, "no target"},
		{"too many words", targets, []string{"server", "a", "b"}, "usage"},
		// Commands of an earlier box: they answer, to say that they are gone.
		{"up without a target", targets, []string{"up"}, "does not bring machines up any more"},
		{"down", targets, []string{"down", "server"}, "does not bring machines down any more"},
		{"a target with a key of an earlier box", "targets: {a: {host: a, start: wake a}}", []string{"a"}, "no longer starts or stops machines"},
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

			if len(w.ssh) != 0 {
				t.Errorf("something ran: %q", w.ssh)
			}
		})
	}
}

// box leads to a machine and leaves its life to the tool that owns it. Asked to
// bring one up, it says so and names that tool where it knows it; a machine
// that cannot be reached is not brought up either, only said how to.
func TestMachinesAreLedToAndNotBroughtUp(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"up", "vm"}); code != 1 {
		t.Fatalf("exit %d", code)
	}

	if got := w.err.String(); !strings.Contains(got, "does not bring machines up any more") || !strings.Contains(got, `for "vm" that is: limactl start default`) {
		t.Errorf("stderr %q", got)
	}

	if len(w.ssh)+len(w.reached) != 0 {
		t.Errorf("something ran: %q %q", w.ssh, w.reached)
	}

	// The VM is stopped: the session does not open, and box says what starts it.
	w = newWorld(t, targets)
	w.unreachable = errors.New("exit status 255")

	if code := w.app.Run(nil); code != 1 || len(w.ssh) != 0 {
		t.Fatalf("exit %d, ran %q", code, w.ssh)
	}

	if got := w.err.String(); !strings.Contains(got, `connecting to "vm": exit status 255`) || !strings.Contains(got, "bring it up first: limactl start default") {
		t.Errorf("stderr %q", got)
	}

	// A plain host: nothing to say about what brings it up.
	w = newWorld(t, targets)
	w.unreachable = errors.New("exit status 255")

	if code := w.app.Run([]string{"server"}); code != 1 || strings.Contains(w.err.String(), "bring it up") {
		t.Errorf("exit %d, stderr %q", code, w.err.String())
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
	w := newWorld(t, "targets: {server: {clipboard_write: true}}")

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if w.copy([]byte("text")) {
		t.Error("the text was claimed with nowhere to put it")
	}
}

// A file dropped on the terminal: the terminal pastes its local path, box
// puts the file on the machine and the program reads the path there.
func TestADroppedFileGoesToTheMachine(t *testing.T) {
	w := newWorld(t, "targets: {server: {drop: true}, quiet: {}}")

	local := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(local, []byte("pixels"), 0o600); err != nil {
		t.Fatal(err)
	}

	w.files = map[string]string{local: "pixels"}

	var sent [][]string

	w.app.Push = func(argv []string, content []byte) ([]byte, error) {
		sent = append(sent, []string{argv[len(argv)-1], string(content)})

		return []byte("/home/u/.box/incoming/photo.png\n"), nil
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if w.typed == nil {
		t.Fatal("drop: true left the keyboard as it is")
	}

	var out bytes.Buffer

	input := w.typed(&out)
	if _, err := io.WriteString(input, "\x1b[200~"+local+"\x1b[201~"); err != nil {
		t.Fatal(err)
	}

	if got, want := out.String(), "\x1b[200~/home/u/.box/incoming/photo.png\x1b[201~"; got != want {
		t.Errorf("the session read %q, want %q", got, want)
	}

	if len(sent) != 1 || sent[0][1] != "pixels" || !strings.Contains(sent[0][0], ".box/incoming") || !strings.Contains(sent[0][0], "'photo.png'") {
		t.Errorf("pushed %q", sent)
	}

	// The path keeps the name the file has here, and the shared folder is
	// where it goes when the target has one.
	w = newWorld(t, "targets: {server: {drop: true, share: ~/exchange}}")
	w.files = map[string]string{local: "pixels"}
	w.app.Push = func(argv []string, content []byte) ([]byte, error) {
		sent = append(sent, []string{argv[len(argv)-1], string(content)})

		return []byte("/home/u/exchange/photo.png\n"), nil
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	out.Reset()

	input = w.typed(&out)
	if _, err := io.WriteString(input, "\x1b[200~"+local+"\x1b[201~"); err != nil {
		t.Fatal(err)
	}

	if got, want := out.String(), "\x1b[200~/home/u/exchange/photo.png\x1b[201~"; got != want {
		t.Errorf("the session read %q, want %q", got, want)
	}

	if len(sent) != 2 || !strings.Contains(sent[1][0], `"/'exchange'/"$n"`) {
		t.Errorf("pushed %q", sent)
	}

	// A target without the option leaves the keyboard alone.
	w = newWorld(t, "targets: {quiet: {}}")

	if code := w.app.Run([]string{"quiet"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if w.typed != nil {
		t.Error("the keyboard was filtered without drop: true")
	}
}

// When the file cannot be put on the machine the paste goes through as it
// came, and a notification says so.
func TestADropThatFailsSaysSo(t *testing.T) {
	w := newWorld(t, "targets: {server: {drop: true}}")

	local := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(local, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}

	w.files = map[string]string{local: "one"}
	w.app.Push = func([]string, []byte) ([]byte, error) {
		return nil, errors.New("the connection is gone")
	}

	var said []string

	w.app.Show = func(target string, notice notify.Notice) {
		said = append(said, target+": "+notice.Title+": "+notice.Body)
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	var out bytes.Buffer

	input := w.typed(&out)
	if _, err := io.WriteString(input, "\x1b[200~"+local+"\x1b[201~"); err != nil {
		t.Fatal(err)
	}

	if got := out.String(); got != "\x1b[200~"+local+"\x1b[201~" {
		t.Errorf("the session read %q", got)
	}

	if len(said) != 1 || !strings.Contains(said[0], "Drop failed") || !strings.Contains(said[0], "the connection is gone") {
		t.Errorf("said %q", said)
	}
}

func TestCompletionOffersTheTargets(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"default", "--generate-shell-completion"}); code != 0 {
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
	w := newWorld(t, "targets: {server: {sync: [{from: ~/.ssh/hosts, to: ~/.ssh/config.d/hosts}, ~/.ssh/id-cert.pub, ~/.ssh/later]}}")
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
	w := newWorld(t, `
targets:
  server:
    secrets:
      - {path: ~/.netrc, command: pass show netrc}
      - {path: ~/.config/gh/token, command: fail}
      - {path: ~/.aws/key, command: gopass show aws}
`)

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{
		`hold "$HOME"/'.netrc' = <pass show netrc>`,
		`hold "$HOME"/'.aws/key' = <gopass show aws>`,
		`session with password ""`,
		`release "$HOME"/'.aws/key'`,
		`release "$HOME"/'.netrc'`,
	}
	if !reflect.DeepEqual(w.events, want) {
		t.Errorf("events\n got %q\nwant %q", w.events, want)
	}

	if got := w.err.String(); got != "box: secret ~/.config/gh/token: the store is locked\n" {
		t.Errorf("stderr %q", got)
	}
}

// The variables are one file, held like a secret, with box-env put beside it.
func TestVariablesAreHeldForTheSession(t *testing.T) {
	w := newWorld(t, `
targets:
  server:
    env:
      - {name: LOOP_SERVER, value: "https://chat.example.org"}
      - {name: GH_TOKEN, command: fail}
      - {name: LOOP_TOKEN, command: two lines}
`)

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{
		`hold "$HOME"/'.local/state/box/env' = # box: SESSION LOOP_SERVER LOOP_TOKEN` + "\n" + `export LOOP_SERVER='https://chat.example.org'` + "\n" +
			"export LOOP_TOKEN='first\nsecond'\n",
		`session with password ""`,
		`release "$HOME"/'.local/state/box/env'`,
	}
	// Each session marks its file with a name of its own.
	w.events[0] = regexp.MustCompile(`# box: \S+ `).ReplaceAllString(w.events[0], "# box: SESSION ")

	if !reflect.DeepEqual(w.events, want) {
		t.Errorf("events\n got %q\nwant %q", w.events, want)
	}

	if want := []string{`"$HOME"/'.local/bin/box-env' = ` + env.Script}; !reflect.DeepEqual(w.pushed, want) {
		t.Errorf("pushed %q", w.pushed)
	}

	if got := w.err.String(); got != "box: env GH_TOKEN: the store is locked\n" {
		t.Errorf("stderr %q", got)
	}
}

// Without variables nothing of this is put on the machine.
func TestNoVariablesNoWrapper(t *testing.T) {
	w := newWorld(t, "targets: {server: }")

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if len(w.pushed) != 0 {
		t.Errorf("pushed %q", w.pushed)
	}
}

// What box holds is removed after half a minute of silence, unless the target
// says to keep it.
func TestSilenceIsTheTargetsChoice(t *testing.T) {
	for setting, want := range map[string]string{"": "30", "on_silence: clear": "30", "on_silence: keep": "0"} {
		w := newWorld(t, `
targets:
  server:
    `+setting+`
    secrets:
      - {path: ~/.netrc, command: pass show netrc}
    env:
      - {name: A, value: b}
`)

		if code := w.app.Run([]string{"server"}); code != 0 {
			t.Fatal(w.err.String())
		}

		// One keeper for the secret and the variables together.
		if !reflect.DeepEqual(w.idle, []string{want}) {
			t.Errorf("%q: the keeper was given %q", setting, w.idle)
		}
	}
}

// The connection is opened first and by itself, the one thing that may ask
// for a key. What box does beside the session rides it: one keeper for all
// that is held, told never to make a connection of its own. A path a real
// file has is said so, and the rest are held.
func TestEverythingBesideTheSessionRidesOneConnection(t *testing.T) {
	config := `
targets:
  server:
    secrets:
      - {path: ~/.netrc, command: pass show netrc}
      - {path: ~/.taken, command: pass show taken}
    env:
      - {name: A, value: b}
`
	w := newWorld(t, config)

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if !reflect.DeepEqual(w.reached, []string{"server"}) || !reflect.DeepEqual(w.riding, []bool{true}) {
		t.Errorf("reached %q, keepers riding %v", w.reached, w.riding)
	}

	if len(w.events) != 5 || w.events[2] != `session with password ""` ||
		w.events[3] != `release "$HOME"/'.local/state/box/env'` || w.events[4] != `release "$HOME"/'.netrc'` {
		t.Errorf("events %q", w.events)
	}

	if got := w.err.String(); got != "box: secret ~/.taken: there is a file at ~/.taken already; box will not replace it\n" {
		t.Errorf("stderr %q", got)
	}

	// A connection with no room left: said once and plainly, whatever was asked
	// of it, and the session still opens.
	w = newWorld(t, config)
	w.app.Hold = func([]string, [][]byte) (func(), []int, error) {
		return nil, nil, errors.New("mux_client_request_session: session request failed: Session open refused by peer")
	}
	w.app.Push = func([]string, []byte) ([]byte, error) {
		return nil, errors.New("exit status 255: mux_client_request_session: session request failed: Session open refused by peer")
	}

	if code := w.app.Run([]string{"server"}); code != 0 || !reflect.DeepEqual(w.events, []string{`session with password ""`}) {
		t.Errorf("exit %d, events %q", code, w.events)
	}

	if got := w.err.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, `the connection to "server" has no room for more`) {
		t.Errorf("stderr %q", got)
	}

	// A machine that cannot be reached: said once, and nothing else is tried.
	w = newWorld(t, config)
	w.unreachable = errors.New("exit status 255")

	if code := w.app.Run([]string{"server"}); code != 1 || len(w.events) != 0 {
		t.Errorf("exit %d, events %q", code, w.events)
	}

	if got := w.err.String(); got != `box: connecting to "server": exit status 255`+"\n" {
		t.Errorf("stderr %q", got)
	}
}

// A bare "box" goes to the default target, and "box default" names it or
// makes another one that, leaving the rest of the file as it was written.
func TestTheDefaultTargetIsShownAndSet(t *testing.T) {
	const written = `# my machines
default: vm   # the one on this computer

targets:
  vm:
    type: lima
  server:
    host: server.example.com   # default: not this line
`

	w := newWorld(t, written)
	path, _ := config.Path(w.app.Getenv)

	if code := w.app.Run([]string{"default"}); code != 0 || w.out.String() != "vm\n" {
		t.Fatalf("default: %d %q %q", code, w.out.String(), w.err.String())
	}

	if code := w.app.Run([]string{"default", "server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	got, _ := os.ReadFile(path)
	if want := strings.Replace(written, "default: vm   #", "default: server   #", 1); string(got) != want {
		t.Errorf("the file is now\n%s\nwant\n%s", got, want)
	}

	// The session of a bare "box" is the new default's.
	if code := w.app.Run(nil); code != 0 || !strings.Contains(strings.Join(w.ssh[0], " "), "server.example.com") {
		t.Errorf("a bare box went to %q, %s", w.ssh, w.err.String())
	}

	// A name that is not a target changes nothing.
	if code := w.app.Run([]string{"default", "nowhere"}); code == 0 || !strings.Contains(w.err.String(), `no target "nowhere"`) {
		t.Errorf("an unknown target: %d %q", code, w.err.String())
	}

	if after, _ := os.ReadFile(path); !bytes.Equal(after, got) {
		t.Errorf("the file changed: %s", after)
	}
}

const behindSudo = `
targets:
  master-0:
    host: master.example.com
    sudo: true
  dev:
    type: d8
    vm: dev-vm
    namespace: team
    via: master-0
`

// The password is asked for only when it will be used, handed to ssh through
// the environment, and forgotten after the session.
func TestSudoPassword(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		answers  map[string]bool
		asked    int
		password string
	}{
		{"sudo wants a password: ask in the terminal", behindSudo, nil, 1, "typed"},
		{"the connection is already open: nothing to ask", behindSudo, map[string]bool{"-O check": true}, 0, ""},
		{"sudo asks nothing there", behindSudo, map[string]bool{"sudo -n true": true}, 0, ""},
		{
			"the password comes from a store: its first line",
			strings.Replace(behindSudo, "sudo: true", "sudo: true\n    sudo_password: two lines", 1),
			nil, 0, "first",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			for word, yes := range tt.answers {
				w.answers[word] = yes
			}

			if code := w.app.Run([]string{"dev"}); code != 0 {
				t.Fatal(w.err.String())
			}

			if len(w.asked) != tt.asked {
				t.Errorf("asked %q", w.asked)
			}

			if want := []string{"session with password " + strconv.Quote(tt.password)}; !reflect.DeepEqual(w.events, want) {
				t.Errorf("events %q, want %q", w.events, want)
			}

			if w.env["BOX_SUDO_PASSWORD"] != "" || w.env["BOX_EXE"] != "/opt/box" {
				t.Errorf("after the session the environment is %q", w.env)
			}
		})
	}
}

func TestSudoPasswordIsAskedByName(t *testing.T) {
	w := newWorld(t, behindSudo)

	if code := w.app.Run([]string{"dev"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if want := []string{"sudo password on master-0: "}; !reflect.DeepEqual(w.asked, want) {
		t.Errorf("asked %q", w.asked)
	}

	// The machine in the middle is asked without our agent.
	if len(w.probes) != 2 || !strings.HasSuffix(w.probes[1], "-a master.example.com sudo -n true") {
		t.Errorf("probes %q", w.probes)
	}
}

const containers = `
targets:
  build:
    host: build.example.com

  master-0:
    host: master.example.com
    sudo: true

  api:
    type: docker
    container: api
    user: dev
    agent: true
    dir: /src

  remote:
    type: docker
    container: api
    via: build

  web:
    type: k8s
    pod: web-0
    namespace: team
    container: app
    context: staging
    via: master-0

  published:
    host: localhost
    port: 2222
`

// A container is an SSH machine like any other: only the way to its SSH server
// differs, and that is one option for ssh.
func TestContainers(t *testing.T) {
	with := func(parts ...[]string) []string { return slices.Concat(parts...) }

	tests := []struct {
		name   string
		target string
		argv   []string
	}{
		{
			// A stopped one is not started: that is docker's to do.
			"a local container: docker exec carries the connection",
			"api",
			with(control("A+api"), []string{"-o", "ProxyCommand=docker exec -i api /usr/sbin/sshd -i -e -o LogLevel=ERROR"},
				[]string{"-A", "-t", "dev@api.docker", auto("/src", "work")}),
		},
		{
			"a container on another machine: docker runs there",
			"remote",
			with(control("remote"), []string{
				"-o", `ProxyCommand='ssh' '-o' 'ControlMaster=auto' '-o' 'ControlPath=~/.ssh/box+build-%%C' '-o' 'ControlPersist=10m' ` +
					`'-a' 'build.example.com' 'docker exec -i api /usr/sbin/sshd -i -e -o LogLevel=ERROR'`,
			}, []string{"-a", "-t", "api.docker", auto("", "work")}),
		},
		{
			"a container that publishes a port is a host",
			"published",
			with(control("published"), []string{"-p", "2222", "-a", "-t", "localhost", auto("", "work")}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, containers)

			if code := w.app.Run([]string{tt.target}); code != 0 {
				t.Fatal(w.err.String())
			}

			if len(w.ssh) != 1 || !reflect.DeepEqual(w.ssh[0], tt.argv) {
				t.Errorf("command\n got %q\nwant %q", w.ssh, tt.argv)
			}
		})
	}
}

// A pod behind a master where kubectl is root's: the same password path as for
// a cluster VM.
func TestPodBehindSudo(t *testing.T) {
	w := newWorld(t, containers)

	if code := w.app.Run([]string{"web"}); code != 0 {
		t.Fatal(w.err.String())
	}

	proxy := w.ssh[0][8]
	for _, want := range []string{
		`ProxyCommand="${BOX_EXE:-box}" _proxy 'ssh' `,
		`'-a' 'master.example.com' `,
		`sudo -n -i kubectl --context staging -n team exec -i web-0 -c app -- /usr/sbin/sshd -i -e -o LogLevel=ERROR"`,
	} {
		if !strings.Contains(proxy, want) {
			t.Errorf("the ProxyCommand has no %s:\n%s", want, proxy)
		}
	}

	if got := w.ssh[0][len(w.ssh[0])-2]; got != "web-0.team.k8s" {
		t.Errorf("the destination is %q", got)
	}

	if want := []string{"sudo password on master-0: "}; !reflect.DeepEqual(w.asked, want) {
		t.Errorf("asked %q", w.asked)
	}
}

func TestContainerList(t *testing.T) {
	w := newWorld(t, containers)

	if code := w.app.Run([]string{"ls"}); code != 0 {
		t.Fatal(w.err.String())
	}

	for _, want := range []string{
		"api        docker  container api",
		"remote     docker  container api, through build",
		"web        k8s     pod web-0 in namespace team, through master-0",
		"published  ssh     host localhost port 2222",
	} {
		if !strings.Contains(w.out.String(), want) {
			t.Errorf("ls has no %q:\n%s", want, w.out.String())
		}
	}
}

// ssh puts the shared connection's socket in ~/.ssh and does not make the
// directory: on a new computer box has to.
func TestTheSocketDirectoryIsMade(t *testing.T) {
	w := newWorld(t, targets)

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if want := []string{"/home/d/.ssh"}; !reflect.DeepEqual(w.made, want) {
		t.Errorf("made %q", w.made)
	}

	// Lima uses the same connection policy with its generated SSH configuration.
	w = newWorld(t, targets)

	if code := w.app.Run([]string{"vm"}); code != 0 || !reflect.DeepEqual(w.made, []string{"/home/d/.ssh"}) {
		t.Errorf("exit %d, made %q", code, w.made)
	}
}

// Two targets may name one machine and reach it two ways. Each keeps its own
// connection, or the second would silently travel the first one's way: a pod
// meant to go through the master was once entered around it.
func TestEachTargetKeepsItsOwnConnection(t *testing.T) {
	w := newWorld(t, `
targets:
  master-0:
    host: master.example.com
    sudo: true
  direct:
    type: k8s
    pod: web-0
  through:
    type: k8s
    pod: web-0
    via: master-0
`)

	for _, target := range []string{"direct", "through"} {
		if code := w.app.Run([]string{target}); code != 0 {
			t.Fatal(w.err.String())
		}
	}

	direct, through := w.ssh[0], w.ssh[1]
	if direct[len(direct)-2] != through[len(through)-2] {
		t.Fatalf("the two do not name one machine: %q, %q", direct, through)
	}

	if direct[4] == through[4] || direct[4] != "ControlPath=/home/d/.ssh/box+direct-%C" {
		t.Errorf("connections: %q and %q", direct[4], through[4])
	}

	// And the way through was really asked for its password.
	if len(w.asked) != 1 {
		t.Errorf("asked %q", w.asked)
	}
}

type noImage struct{}

func (noImage) Image() []byte { return nil }

// What programs on the machine have to say is shown here under the target's
// name for as long as the session lasts; a target may decline it, and a
// computer with nothing to show it with does not ask.
func TestNotificationsForTheSession(t *testing.T) {
	config := "targets: {server: {notifications: true}, quiet: {}}"

	w := newWorld(t, config)

	var shown []string

	w.app.Show = func(target string, notice notify.Notice) {
		shown = append(shown, target+": "+notice.App+": "+notice.Title)
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{"notifications on server", `session with password ""`, "notifications off"}
	if !reflect.DeepEqual(w.events, want) || !reflect.DeepEqual(shown, []string{"server: make: done"}) {
		t.Errorf("events %q, shown %q", w.events, shown)
	}

	// Declined by the target.
	w = newWorld(t, config)
	w.app.Show = func(string, notify.Notice) {}

	if code := w.app.Run([]string{"quiet"}); code != 0 || len(w.events) != 1 {
		t.Errorf("exit %d, events %q", code, w.events)
	}

	// Nothing to show it with on this computer: nothing is put on the machine.
	w = newWorld(t, config)

	if code := w.app.Run([]string{"server"}); code != 0 || len(w.events) != 1 {
		t.Errorf("exit %d, events %q", code, w.events)
	}
}

// A port the target lists answers on this computer for the session, asked of
// the connection that is open and taken away after. One that cannot be had is
// said so, and the session opens.
func TestPortsOfTheMachineAnswerHereForTheSession(t *testing.T) {
	w := newWorld(t, "targets: {server: {ports: [3000, \"8080:80\"]}}")
	w.answers["-O forward"] = true
	w.answers["-O cancel"] = true

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	var asked []string

	for _, probe := range w.probes {
		asked = append(asked, probe[strings.Index(probe, "-O "):])
	}

	sort.Strings(asked)

	want := []string{
		"-O cancel -L localhost:3000:localhost:3000 server", "-O cancel -L localhost:8080:localhost:80 server",
		"-O forward -L localhost:3000:localhost:3000 server", "-O forward -L localhost:8080:localhost:80 server",
	}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %q", asked)
	}

	w = newWorld(t, "targets: {server: {ports: [3000]}}")

	if code := w.app.Run([]string{"server"}); code != 0 || !strings.Contains(w.err.String(), "box: port 3000: port 3000 of this computer is taken") {
		t.Errorf("exit %d, stderr %q", code, w.err.String())
	}
}

// A page that is on the machine, or comes back to it after a sign-in, gets the
// machine's port here before the browser is sent to it.
func TestAPageThatLeadsBackToTheMachineGetsItsPort(t *testing.T) {
	w := newWorld(t, "targets: {server: {open: true, open_ports: true}}")
	w.answers["-O forward"] = true

	var opened []string

	w.app.Open = func(address string) { opened = append(opened, address) }
	w.app.Notify = func(_ []string, home notify.Home) (func(), error) {
		// By now the port has to be there.
		home.Open("https://gitlab.example.org/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A7171%2Fauth")

		opened = append(opened, "after "+strings.Join(w.probes, "; "))

		return func() {}, nil
	}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	if len(opened) != 2 || !strings.HasPrefix(opened[0], "https://gitlab.example.org/") || !strings.Contains(opened[1], "-O forward -L localhost:7171:localhost:7171 server") {
		t.Errorf("opened %q", opened)
	}
}

func TestLoopbackLinksRequireAnActiveForward(t *testing.T) {
	for _, cfg := range []string{
		"{open: true}",
		"{open: true, open_ports: true}",
		"{open: true, ports: [3000]}",
	} {
		t.Run(cfg, func(t *testing.T) {
			w := newWorld(t, "targets: {server: "+cfg+"}")
			w.app.Open = func(address string) { t.Errorf("opened %s without a forward", address) }
			w.app.Notify = func(_ []string, home notify.Home) (func(), error) {
				home.Open("http://localhost:3000/")
				return func() {}, nil
			}

			if code := w.app.Run([]string{"server"}); code != 0 {
				t.Fatal(w.err.String())
			}
		})
	}
}

// A page is opened here only for a target that was allowed it: a machine that
// opens pages in this browser has to be one you trust.
func TestOpeningOnlyForATargetThatMay(t *testing.T) {
	config := "targets: {server: , trusted: {open: true, receive_files: true}}"

	var opened []string

	open := func(address string) { opened = append(opened, address) }

	w := newWorld(t, config)
	w.app.Show = func(string, notify.Notice) {}
	w.app.Open = open

	if code := w.app.Run([]string{"server"}); code != 0 || len(opened) != 0 {
		t.Errorf("exit %d, opened %q: %s", code, opened, w.err.String())
	}

	w = newWorld(t, config)
	w.app.Open = open
	w.app.File = func(name string, content io.Reader) string {
		text, _ := io.ReadAll(content)
		opened = append(opened, name+": "+string(text))

		return "/cache/" + name
	}

	if code := w.app.Run([]string{"trusted"}); code != 0 || !reflect.DeepEqual(opened, []string{"https://example.org/", "photo.jpg: pixels"}) {
		t.Errorf("exit %d, opened %q: %s", code, opened, w.err.String())
	}

	// No browser to open with on this computer, nothing else wanted: no channel.
	w = newWorld(t, config)

	if code := w.app.Run([]string{"trusted"}); code != 0 || len(w.events) != 1 {
		t.Errorf("exit %d, events %q", code, w.events)
	}
}

func TestOpenReceivedFiles(t *testing.T) {
	for _, tc := range []struct {
		name, config, saved, wantError string
		wantSave, wantOpen, badConfig  bool
	}{
		{name: "disabled", config: "{}"},
		{name: "save only", config: "{receive_files: true, open: true}", saved: "/cache/photo.jpg", wantSave: true},
		{name: "open saved file", config: "{receive_files: true, open_files: true}", saved: "/cache/photo.jpg", wantSave: true, wantOpen: true},
		{name: "save failed", config: "{receive_files: true, open_files: true}", wantSave: true},
		{name: "opener failed", config: "{receive_files: true, open_files: true}", saved: "/cache/photo.jpg", wantSave: true, wantOpen: true, wantError: `could not open "/cache/photo.jpg": no viewer`},
		{name: "must allow receiving", config: "{open_files: true}", badConfig: true, wantError: "open_files requires receive_files: true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "targets: {server: "+tc.config+"}")

			var saveCalled, openCalled bool

			w.app.Open = func(string) {}
			w.app.File = func(name string, _ io.Reader) string {
				saveCalled = true
				return tc.saved
			}
			w.app.OpenFile = func(path string) error {
				openCalled = true

				if !saveCalled || path != tc.saved {
					t.Errorf("opened %q, want saved path %q", path, tc.saved)
				}

				if tc.wantError != "" {
					return errors.New("no viewer")
				}

				return nil
			}

			if code := w.app.Run([]string{"server"}); (code != 0) != tc.badConfig {
				t.Errorf("exit %d: %s", code, w.err.String())
			}

			if saveCalled != tc.wantSave || openCalled != tc.wantOpen {
				t.Errorf("saved %t, opened %t; want %t, %t", saveCalled, openCalled, tc.wantSave, tc.wantOpen)
			}

			if tc.wantError != "" && !strings.Contains(w.err.String(), tc.wantError) {
				t.Errorf("stderr %q, want %q", w.err.String(), tc.wantError)
			}
		})
	}
}

// The image channel is opened for the session and closed after it, on a
// computer that has a clipboard to read; a target may decline it.
func TestImagesForTheSession(t *testing.T) {
	config := "targets: {server: {images: true}, quiet: {}}"

	w := newWorld(t, config)
	w.app.Images = noImage{}

	if code := w.app.Run([]string{"server"}); code != 0 {
		t.Fatal(w.err.String())
	}

	want := []string{"images on server", `session with password ""`, "images off"}
	if !reflect.DeepEqual(w.events, want) {
		t.Errorf("events %q, want %q", w.events, want)
	}

	// Declined by the target.
	w = newWorld(t, config)
	w.app.Images = noImage{}

	if code := w.app.Run([]string{"quiet"}); code != 0 || len(w.events) != 1 {
		t.Errorf("exit %d, events %q", code, w.events)
	}

	// No clipboard on this computer: nothing is put on the machine.
	w = newWorld(t, config)

	if code := w.app.Run([]string{"server"}); code != 0 || len(w.events) != 1 {
		t.Errorf("exit %d, events %q", code, w.events)
	}
}

// What holds the session is the user's choice: a multiplexer box knows, a
// command of their own, or nothing.
func TestMultiplexers(t *testing.T) {
	w := newWorld(t, `
targets:
  t: {multiplexer: tmux}
  z: {multiplexer: zellij, dir: ~/w}
  hd: {multiplexer: herdr}
  n: {multiplexer: none}
  own: {attach: "screen -xRR {session}"}
  fixed: {attach: "abduco -A main"}
`)

	tests := []struct {
		args []string
		line string
	}{
		{[]string{"t"}, "exec tmux new-session -A -s 'work'"},
		{[]string{"t", "api"}, "exec tmux new-session -A -s 'api'"},
		{[]string{"z"}, `cd "$HOME"/'w'; exec zellij attach --create 'work'`},
		{[]string{"z", "api"}, `cd "$HOME"/'w'; exec zellij attach --create 'api'`},
		{[]string{"hd"}, "exec herdr"},
		{[]string{"own"}, "screen -xRR 'work'"},
		{[]string{"own", "api"}, "screen -xRR 'api'"},
		{[]string{"fixed"}, "abduco -A main"},
	}

	for _, tt := range tests {
		w.ssh = nil

		if code := w.app.Run(tt.args); code != 0 {
			t.Fatalf("%q: %s", tt.args, w.err.String())
		}

		if got := w.ssh[0][len(w.ssh[0])-1]; got != fallback+tt.line {
			t.Errorf("%q runs %q, want %q", tt.args, got, fallback+tt.line)
		}
	}

	// A shell is ssh's own: no command at all.
	w.ssh = nil

	if code := w.app.Run([]string{"n"}); code != 0 || w.ssh[0][len(w.ssh[0])-1] != "n" {
		t.Errorf("a plain shell: exit %d, %q", code, w.ssh)
	}

	// And a name means nothing where sessions have none.
	for _, args := range [][]string{{"n", "api"}, {"hd", "api"}, {"fixed", "api"}} {
		w.err.Reset()

		if code := w.app.Run(args); code != 1 || !strings.Contains(w.err.String(), "no sessions to name") {
			t.Errorf("%q: exit %d, %q", args, code, w.err.String())
		}
	}
}
