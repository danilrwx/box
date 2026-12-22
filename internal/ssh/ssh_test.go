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
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

const fallback = `if [ -n "${TERM:-}" ] && command -v infocmp >/dev/null 2>&1 && ! infocmp "$TERM" >/dev/null 2>&1 && infocmp xterm-256color >/dev/null 2>&1; then export TERM=xterm-256color; fi
`

func TestClipboardSession(t *testing.T) {
	run := t.TempDir()

	dir := filepath.Join(run, "box", "clip")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "wayland")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = listener.Close() }()

	machine := config.Machine{
		Destination: "server",
		Multiplexer: config.Custom,
		Attach:      `printf '%s\n' "$XDG_SESSION_TYPE" "${WAYLAND_DISPLAY:-}"`,
	}

	for _, test := range []struct {
		name    string
		enabled bool
		display string
		want    string
	}{
		{"headless", true, "", "wayland\n" + socket + "\n"},
		{"desktop", true, ":1", "tty\n\n"},
		{"clipboard disabled", false, "", "tty\n\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			argv := ssh.Attach(machine, "/home/d", "work", test.enabled, false)
			cmd := exec.Command("sh", "-c", argv[len(argv)-1])
			cmd.Env = []string{"XDG_RUNTIME_DIR=" + run, "XDG_SESSION_TYPE=tty", "DISPLAY=" + test.display}

			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != test.want {
				t.Fatalf("session reported %q, %v; want %q", out, err, test.want)
			}
		})
	}
}

func TestBrowserSession(t *testing.T) {
	home := t.TempDir()
	machine := config.Machine{
		Destination: "server",
		Multiplexer: config.Custom,
		Attach:      `printf '%s' "${BROWSER:-}"`,
	}

	for _, test := range []struct {
		name, display, browser, want string
		enabled                      bool
	}{
		{name: "headless", enabled: true, want: "xdg-open"},
		{name: "existing browser", enabled: true, browser: "custom-browser", want: "custom-browser"},
		{name: "graphical session", enabled: true, display: ":1"},
		{name: "opening disabled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			argv := ssh.Attach(machine, home, "work", false, test.enabled)
			cmd := exec.Command("sh", "-c", argv[len(argv)-1])

			cmd.Env = []string{"HOME=" + home, "DISPLAY=" + test.display}
			if test.browser != "" {
				cmd.Env = append(cmd.Env, "BROWSER="+test.browser)
			}

			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != test.want {
				t.Fatalf("browser = %q, %v; want %q", out, err, test.want)
			}
		})
	}
}

func TestBrowserForNewTmuxPanes(t *testing.T) {
	bin := t.TempDir()

	const tmux = `#!/bin/sh
case $1 in
  has-session) exit "$TMUX_HAS_SESSION" ;;
  show-environment)
    if [ "$2" = -g ] && [ -n "$TMUX_GLOBAL_BROWSER" ]; then
      printf 'BROWSER=%s\n' "$TMUX_GLOBAL_BROWSER"
    elif [ "$4" = BROWSER ] && [ -n "$TMUX_BROWSER" ]; then
      printf 'BROWSER=%s\n' "$TMUX_BROWSER"
    fi
    ;;
  *) printf '%s\n' "$*" ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(tmux), 0o700); err != nil {
		t.Fatal(err)
	}

	machine := config.Machine{Destination: "server", Multiplexer: "tmux"}
	argv := ssh.Attach(machine, "/home/d", "work", false, true)

	for _, test := range []struct {
		name, hasSession, browser, global, want string
	}{
		{"new session", "1", "", "", "new-session -A -s work -e BROWSER=xdg-open\n"},
		{"new panes in an existing session", "0", "", "", "set-environment -t =work BROWSER xdg-open\nnew-session -A -s work\n"},
		{"browser already set", "0", "custom", "", "new-session -A -s work\n"},
		{"global browser already set", "1", "", "custom", "new-session -A -s work\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := exec.Command("sh", "-c", argv[len(argv)-1])
			cmd.Env = []string{"PATH=" + bin, "TMUX_HAS_SESSION=" + test.hasSession, "TMUX_BROWSER=" + test.browser, "TMUX_GLOBAL_BROWSER=" + test.global}

			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != test.want {
				t.Fatalf("tmux commands = %q, %v; want %q", out, err, test.want)
			}
		})
	}
}

func TestAttach(t *testing.T) {
	tests := []struct {
		name    string
		machine config.Machine
		session string
		want    []string
	}{
		{
			"a host: one shared connection and the tmux session",
			config.Machine{Name: "home", Destination: "server", Multiplex: true, Agent: true, SSHArgs: []string{"-A"}, Multiplexer: "tmux", Dir: "~/w"},
			"work",
			[]string{
				"ssh", "-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box+A+home-%C", "-o", "ControlPersist=10m",
				"-A", "-t", "server", `cd "$HOME"/'w'; exec tmux new-session -A -s 'work'`,
			},
		},
		{
			"Lima uses its generated configuration and a box connection",
			config.Machine{Name: "vm", Destination: "lima-default", Multiplex: true, SSHArgs: []string{"-F", "~/.lima/default/ssh.config"}, Multiplexer: "tmux"},
			"api",
			[]string{
				"ssh", "-o", "ControlMaster=auto", "-o", "ControlPath=/home/d/.ssh/box+vm-%C", "-o", "ControlPersist=10m",
				"-F", "/home/d/.lima/default/ssh.config", "-t", "lima-default", "exec tmux new-session -A -s 'api'",
			},
		},
		{
			"no session is a login shell",
			config.Machine{Destination: "cloud@dev.team", Multiplexer: "none"},
			"",
			[]string{"ssh", "-t", "cloud@dev.team"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.want) > 3 {
				tt.want[len(tt.want)-1] = fallback + tt.want[len(tt.want)-1]
			}

			if got := ssh.Attach(tt.machine, "/home/d", tt.session, false, false); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// Without a multiplexer named, the machine decides: tmux if it has one, a shell
// if it does not. Run for real with a PATH that has neither, then one that has.
func TestTheMachineDecides(t *testing.T) {
	line := ssh.SessionCommand(config.Machine{Multiplexer: config.Auto, Dir: "~/my code"}, "work")

	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "my code"), 0o755); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	shellScript := "#!/bin/sh\necho \"a shell in $(pwd) with $*\"\n"

	if err := os.WriteFile(filepath.Join(bin, "myshell"), []byte(shellScript), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	run := func() string {
		cmd := exec.Command("/bin/sh", "-c", line)
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "SHELL=" + filepath.Join(bin, "myshell")}

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}

		return strings.TrimSpace(string(out))
	}

	if got, want := run(), "a shell in "+filepath.Join(home, "my code")+" with -l"; got != want {
		t.Errorf("without tmux: %q, want %q", got, want)
	}

	tmux := "#!/bin/sh\necho \"tmux in $(pwd) with $*\"\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(tmux), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	if got, want := run(), "tmux in "+filepath.Join(home, "my code")+" with new-session -A -s work"; got != want {
		t.Errorf("with tmux: %q, want %q", got, want)
	}
}

// What Write asks the machine to run must leave exactly the file, whole.
func TestWriteReplacesTheFile(t *testing.T) {
	home := t.TempDir()
	argv := ssh.Write(config.Machine{Destination: "server"}, "/home/d", ".ssh/my hosts/work_hosts")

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

		got, err := os.ReadFile(filepath.Join(dir, "work_hosts"))
		if err != nil || string(got) != content {
			t.Fatalf("the file is %q, %v", got, err)
		}

		entries, _ := os.ReadDir(dir)
		if info, _ := os.Stat(dir); len(entries) != 1 || info.Mode().Perm() != 0o700 {
			t.Errorf("the directory has %d entries, mode %v", len(entries), info.Mode().Perm())
		}

		if info, _ := os.Stat(filepath.Join(dir, "work_hosts")); info.Mode().Perm() != 0o600 {
			t.Errorf("the file has mode %v", info.Mode().Perm())
		}
	}
}

// What Drop asks the machine to run puts a dropped file under the home and
// says where: the same path for the same content, another name for another
// file with the same name, never a copy of a file that is already there.
func TestDropPutsAFileAndSaysWhere(t *testing.T) {
	home := t.TempDir()
	machine := config.Machine{Destination: "server"}

	drop := func(rel, name, content string) (string, error) {
		t.Helper()

		argv := ssh.Drop(machine, "/home/d", rel, name)
		if !reflect.DeepEqual(argv[:2], []string{"ssh", "server"}) || len(argv) != 3 {
			t.Fatalf("argv = %q", argv)
		}

		cmd := exec.Command("sh", "-c", argv[2])
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		cmd.Stdin = strings.NewReader(content)

		out, err := cmd.CombinedOutput()

		return strings.TrimSuffix(string(out), "\n"), err
	}

	incoming := filepath.Join(home, ".box", "incoming")
	report := filepath.Join(incoming, "report.pdf")

	got, err := drop(".box/incoming", "report.pdf", "one")
	if err != nil || got != report {
		t.Fatalf("first drop = %q, %v; want %q", got, err, report)
	}

	if content, err := os.ReadFile(got); err != nil || string(content) != "one" {
		t.Errorf("the file is %q, %v", content, err)
	}

	if info, err := os.Stat(got); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file has mode %v, %v", info.Mode().Perm(), err)
	}

	if got, err = drop(".box/incoming", "report.pdf", "one"); err != nil || got != report {
		t.Errorf("the same file again = %q, %v; want %q", got, err, report)
	}

	second := filepath.Join(incoming, "report-1.pdf")
	if got, err = drop(".box/incoming", "report.pdf", "two"); err != nil || got != second {
		t.Errorf("another file with the name = %q, %v; want %q", got, err, second)
	}

	if content, err := os.ReadFile(second); err != nil || string(content) != "two" {
		t.Errorf("the second file is %q, %v", content, err)
	}

	spaced := filepath.Join(incoming, "with space.txt")
	if got, err = drop(".box/incoming", "with space.txt", "three"); err != nil || got != spaced {
		t.Errorf("a name with a space = %q, %v; want %q", got, err, spaced)
	}

	shared := filepath.Join(home, "exchange", "photo.png")
	if got, err = drop("exchange", "photo.png", "png"); err != nil || got != shared {
		t.Errorf("into the shared folder = %q, %v; want %q", got, err, shared)
	}

	entries, err := os.ReadDir(incoming)
	if err != nil {
		t.Fatal(err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".drop-") {
			t.Errorf("a temporary file is left: %s", entry.Name())
		}
	}
}

// What Install asks the machine to run leaves a program of box's own that can
// be run, replaces an older one, and leaves someone else's file alone.
func TestInstallPutsAProgram(t *testing.T) {
	home := t.TempDir()
	argv := ssh.Install(config.Machine{Destination: "server"}, "/home/d", ".local/bin/box-env")
	file := filepath.Join(home, ".local", "bin", "box-env")

	install := func(content string) (string, error) {
		cmd := exec.Command("sh", "-c", argv[2])
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		cmd.Stdin = strings.NewReader(content)

		out, err := cmd.CombinedOutput()

		return string(out), err
	}

	for _, content := range []string{"#!/bin/sh\n# Put here by box.\necho one\n", "#!/bin/sh\n# Put here by box.\necho two\n"} {
		if out, err := install(content); err != nil {
			t.Fatalf("%v: %s", err, out)
		}

		got, err := os.ReadFile(file)
		if err != nil || string(got) != content {
			t.Fatalf("the file is %q, %v", got, err)
		}

		if info, _ := os.Stat(file); info.Mode().Perm()&0o100 == 0 {
			t.Errorf("the file has mode %v", info.Mode().Perm())
		}
	}

	if err := os.WriteFile(file, []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	out, err := install("#!/bin/sh\n# Put here by box.\necho three\n")
	if err == nil || !strings.Contains(out, "box will not replace it") {
		t.Errorf("someone else's file: %v, %q", err, out)
	}

	if got, _ := os.ReadFile(file); string(got) != "#!/bin/sh\necho mine\n" {
		t.Errorf("the file became %q", got)
	}

	if entries, _ := os.ReadDir(filepath.Dir(file)); len(entries) != 1 {
		t.Errorf("%d files left beside it", len(entries))
	}
}

func TestShellInADirectory(t *testing.T) {
	got := ssh.Attach(config.Machine{Destination: "server", Multiplexer: config.None, Dir: "~/w"}, "/home/d", "", false, false)

	want := []string{"ssh", "-t", "server", fallback + `cd "$HOME"/'w'; exec "${SHELL:-sh}" -l`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Attach = %q", got)
	}
}

func TestTerminalFallback(t *testing.T) {
	bin := t.TempDir()

	script := "#!/bin/sh\ncase $1 in known|xterm-256color) exit 0;; *) exit 1;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "infocmp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	machine := config.Machine{Destination: "server", Multiplexer: config.Custom, Attach: `printf '%s' "${TERM:-}"`}
	line := ssh.Attach(machine, "", "work", false, false)

	for _, test := range []struct{ term, want string }{
		{"known", "known"}, {"unknown", "xterm-256color"}, {"", ""},
	} {
		t.Run(test.term, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", line[len(line)-1])
			cmd.Env = []string{"PATH=" + bin, "TERM=" + test.term}

			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != test.want {
				t.Fatalf("TERM = %q, err = %v; want %q", out, err, test.want)
			}
		})
	}
}
