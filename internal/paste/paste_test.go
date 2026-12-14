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

package paste_test

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/paste"
	"github.com/danilrwx/box/internal/shell"
)

// A PNG in name only: what matters is that every byte arrives, the zero and the
// line feeds included.
var image = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00"), bytes.Repeat([]byte("pixel\n\x00"), 40000)...)

type clipboard struct {
	mu    sync.Mutex
	image []byte
}

func (c *clipboard) Image() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.image
}

func (c *clipboard) set(image []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.image = image
}

// machine is the far end, run right here: a home and a runtime directory of its
// own, the server script, and box's side answering it.
type machine struct {
	t         *testing.T
	home, run string
	clipboard *clipboard
	copied    chan []byte
	hangUp    func()
	gone      chan struct{}
}

func start(t *testing.T, idle, beat time.Duration) *machine {
	t.Helper()

	return startOnRuntime(t, idle, beat, t.TempDir())
}

func startOnRuntime(t *testing.T, idle, beat time.Duration, run string) *machine {
	t.Helper()

	return startClipboard(t, idle, beat, run, "", "")
}

func startClipboard(t *testing.T, idle, beat time.Duration, run, session, tmuxEnv string) *machine {
	t.Helper()

	needBash(t)

	m := &machine{
		t: t, home: t.TempDir(), run: run, clipboard: &clipboard{},
		copied: make(chan []byte, 1), gone: make(chan struct{}),
	}

	// What the machine's end complains of is kept and shown when a test fails.
	// It runs as it does for real, untraced: tracing slowed it enough to hide a
	// race once.
	trace, err := os.Create(filepath.Join(t.TempDir(), "complaints"))
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", "-c", paste.Server(idle, session))

	cmd.Env = append(m.env(), "TMUX="+tmuxEnv)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	cmd.Stderr = trace

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = trace.Close()

		if !t.Failed() {
			return
		}

		steps, _ := os.ReadFile(trace.Name())

		lines := strings.Split(strings.TrimSpace(string(steps)), "\n")
		t.Logf("the machine's end said:\n%s", strings.Join(lines[max(0, len(lines)-120):], "\n"))
	})

	questions := bufio.NewReader(stdout)
	if line, err := questions.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the machine said %q, %v", line, err)
	}

	go func() {
		_ = paste.Serve(questions, stdin, m.clipboard, func(data []byte) bool {
			m.copied <- data
			return true
		}, nil, beat)
		_ = cmd.Wait()

		close(m.gone)
	}()

	m.hangUp = func() { _ = stdin.Close() }

	t.Cleanup(func() {
		m.hangUp()
		<-m.gone
	})

	return m
}

func (m *machine) env() []string {
	path := filepath.Join(m.home, paste.Bin) + ":" + filepath.Join(m.home, "real") + ":" + os.Getenv("PATH")

	return []string{"HOME=" + m.home, "XDG_RUNTIME_DIR=" + m.run, "PATH=" + path}
}

// call is a program on the machine calling a clipboard tool, the way Claude Code
// does.
func (m *machine) call(stdin string, name string, args ...string) ([]byte, error) {
	// The first one on the machine's PATH, which is ours.
	cmd := exec.Command(filepath.Join(m.home, paste.Bin, name), args...)
	cmd.Env = m.env()
	cmd.Stdin = strings.NewReader(stdin)

	began := time.Now()
	out, err := cmd.Output()

	// What the tool said for itself, when it failed: the only trace there is.
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		m.t.Logf("%s %v after %v: %s", name, args, time.Since(began).Round(time.Millisecond), exit.Stderr)
	} else if err != nil {
		m.t.Logf("%s %v after %v: %v", name, args, time.Since(began).Round(time.Millisecond), err)
	}

	return out, err
}

func TestAnImageReachesTheProgramThatAsks(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)

	// Nothing on the clipboard: the tools say so, as the real ones would.
	if out, err := m.call("", "xclip", "-selection", "clipboard", "-o", "-t", "TARGETS"); err == nil {
		t.Errorf("an empty clipboard offered %q", out)
	}

	m.clipboard.set(image)

	for _, tool := range [][]string{
		{"xclip", "-selection", "clipboard", "-o", "-t"},
		{"wl-paste", "--type"},
	} {
		list := append(append([]string{}, tool[1:]...), "TARGETS")
		if tool[0] == "wl-paste" {
			list = []string{"--list-types"}
		}

		types, err := m.call("", tool[0], list...)
		if err != nil || string(types) != "image/png\n" {
			t.Fatalf("%s lists %q, %v", tool[0], types, err)
		}

		got, err := m.call("", tool[0], append(append([]string{}, tool[1:]...), "image/png")...)
		if err != nil || !bytes.Equal(got, image) {
			t.Fatalf("%s returned %d bytes of %d, %v", tool[0], len(got), len(image), err)
		}
	}
}

func TestTmuxReadsPNGThroughTheBoxClipboard(t *testing.T) {
	for _, tool := range []string{"tmux", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("requires %s", tool)
		}
	}

	root := t.TempDir()
	socket := filepath.Join(root, "tmux")
	tmux := func(args ...string) string {
		t.Helper()

		out, err := exec.Command("tmux", append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %s (%v)", args, out, err)
		}

		return strings.TrimSpace(string(out))
	}
	tmux("new-session", "-d", "-s", "work", "sh")
	t.Cleanup(func() { tmux("kill-server") })

	logged := tmux("display-message", "-p", "-t", "work", "#{pane_id}")
	logPath := filepath.Join(root, "pane.log")
	tmux("pipe-pane", "-O", "-t", logged, "cat > "+shell.Quote(logPath))

	m := startClipboard(t, 30*time.Second, time.Second, root, "work", socket+",0,0")
	m.clipboard.set(image)

	program := `import os, sys, time, tty
from pathlib import Path
tty.setraw(0)
if os.read(0, 1) != b"v":
    sys.exit(1)
os.write(1, b"\x1b[?5522$p\x1b]5522;type=read;")
time.sleep(0.1)
os.write(1, b"aW1hZ2UvcG5n\x1b\\")
data = b""
while b"status=DONE\x1b\\" not in data:
    data += os.read(0, 8192)
Path(sys.argv[1]).write_bytes(data)
time.sleep(20)
`
	reply := filepath.Join(root, "reply")
	pane := tmux("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", "work",
		"python3 -c "+shell.Quote(program)+" "+shell.Quote(reply))
	wait := func(condition func() bool) {
		t.Helper()

		for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
			if condition() {
				return
			}
		}

		t.Fatal("timed out waiting for tmux clipboard")
	}
	wait(func() bool { return tmux("display-message", "-p", "-t", pane, "#{pane_pipe}") == "1" })
	tmux("send-keys", "-t", pane, "v")

	var response []byte

	wait(func() bool {
		response, _ = os.ReadFile(reply)
		return bytes.HasSuffix(response, []byte("\x1b]5522;type=read:status=DONE\x1b\\"))
	})

	if !bytes.HasPrefix(response, []byte("\x1b[?5522;2$y\x1b]5522;type=read:status=OK\x1b\\")) {
		t.Fatal("missing clipboard mode report or status")
	}

	var decoded []byte

	for _, packet := range bytes.Split(response, []byte("\x1b\\")) {
		data, ok := bytes.CutPrefix(packet, []byte("\x1b]5522;type=read:status=DATA:mime=aW1hZ2UvcG5n;"))
		if ok {
			var err error

			decoded, err = base64.StdEncoding.AppendDecode(decoded, data)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	if !bytes.Equal(decoded, image) {
		t.Fatalf("received %d of %d PNG bytes", len(decoded), len(image))
	}

	tmux("send-keys", "-t", logged, "echo original-pipe", "Enter")
	wait(func() bool {
		data, _ := os.ReadFile(logPath)
		return bytes.Contains(data, []byte("original-pipe"))
	})
	m.hangUp()
	wait(func() bool { return tmux("display-message", "-p", "-t", pane, "#{pane_pipe}") == "0" })
}

func TestWaylandTransfersImagesInAndTextOut(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Wayland clipboard is served on Linux")
	}

	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("the Wayland clipboard requires Python 3")
	}

	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	words := func(values ...uint32) []byte {
		data := make([]byte, 0, len(values)*4)
		for _, value := range values {
			data = binary.NativeEndian.AppendUint32(data, value)
		}

		return data
	}
	wireString := func(value string) []byte {
		size := len(value) + 1
		padding := (4 - size%4) % 4

		return append(append(words(uint32(size)), value...), make([]byte, 1+padding)...)
	}
	send := func(conn *net.UnixConn, object, opcode uint32, body, fd []byte) {
		t.Helper()

		header := uint32(8+len(body))<<16 | opcode
		if _, _, err := conn.WriteMsgUnix(append(words(object, header), body...), fd, nil); err != nil {
			t.Fatal(err)
		}
	}

	socket := filepath.Join(m.run, "box", "clip", "wayland")
	checkImage := func(want []byte) {
		t.Helper()

		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = conn.Close() }()

		send(conn, 1, 1, words(2), nil) // wl_display.get_registry
		send(conn, 2, 0, append(append(words(1), wireString("wl_seat")...), words(2, 3)...), nil)
		send(conn, 2, 0, append(append(words(2), wireString("ext_data_control_manager_v1")...), words(1, 4)...), nil)
		send(conn, 4, 1, words(5, 3), nil) // ext_data_control_manager_v1.get_data_device

		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = read.Close() }()
		defer func() { _ = write.Close() }()

		if err := read.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}

		send(conn, 0xff000000, 0, wireString("image/png"), syscall.UnixRights(int(write.Fd())))
		_ = write.Close()

		got, err := io.ReadAll(read)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("Wayland offer gave %d of %d PNG bytes, %v", len(got), len(want), err)
		}
	}

	checkImage(image)

	func() {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()

		if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}

		send(conn, 1, 1, words(2), nil)
		send(conn, 2, 0, append(append(words(1), wireString("wl_seat")...), words(2, 3)...), nil)
		send(conn, 2, 0, append(append(words(2), wireString("ext_data_control_manager_v1")...), words(1, 4)...), nil)
		send(conn, 4, 1, words(5, 3), nil) // get_data_device
		send(conn, 4, 0, words(6), nil)    // create_data_source
		send(conn, 6, 0, wireString("text/plain;charset=utf-8"), nil)
		send(conn, 5, 0, words(6), nil) // set_selection

		want := strings.Repeat("строка\n", 6000)

		var events bytes.Buffer

		for {
			data := make([]byte, 4096)
			control := make([]byte, syscall.CmsgSpace(4))

			n, count, _, _, err := conn.ReadMsgUnix(data, control)
			if err != nil {
				t.Fatal(err)
			}

			events.Write(data[:n])

			if count == 0 {
				continue
			}

			messages, err := syscall.ParseSocketControlMessage(control[:count])
			if err != nil || len(messages) != 1 {
				t.Fatalf("copy descriptor message: %v, %v", messages, err)
			}

			fds, err := syscall.ParseUnixRights(&messages[0])
			if err != nil || len(fds) != 1 {
				t.Fatalf("copy descriptor: %v, %v", fds, err)
			}

			pipe := os.NewFile(uintptr(fds[0]), "Wayland copy")
			_, writeErr := io.WriteString(pipe, want)
			_ = pipe.Close()

			if writeErr != nil {
				t.Fatal(writeErr)
			}

			break
		}

		cancelled := words(6, 8<<16|1)
		for !bytes.Contains(events.Bytes(), cancelled) {
			buf := make([]byte, 256)

			n, err := conn.Read(buf)
			if err != nil {
				t.Fatal(err)
			}

			events.Write(buf[:n])
		}

		select {
		case text := <-m.copied:
			if string(text) != want {
				t.Fatalf("Wayland forwarded %d of %d bytes", len(text), len(want))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the copied text did not reach box")
		}
	}()

	m.hangUp()
	<-m.gone
	reconnected := startOnRuntime(t, 30*time.Second, time.Hour, m.run)

	nextImage := append(bytes.Clone(image), []byte("new clipboard")...)
	reconnected.clipboard.set(nextImage)

	checkImage(nextImage)
}

// The clipboard may hold a password. Whatever is asked, text does not leave.
func TestTextIsNeverGiven(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	for _, args := range [][]string{
		{"xclip", "-selection", "clipboard", "-o"},
		{"xclip", "-selection", "clipboard", "-o", "-t", "text/plain"},
		{"xclip", "-o", "-t", "UTF8_STRING"},
		{"wl-paste"},
		{"wl-paste", "--type", "text/plain"},
		{"wl-paste", "--no-newline"},
	} {
		if out, err := m.call("", args[0], args[1:]...); err == nil || len(out) != 0 {
			t.Errorf("%q gave %d bytes, %v", args, len(out), err)
		}
	}
}

// Several programs may ask at once; each gets a whole answer of its own.
func TestQuestionsDoNotMix(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	var wg sync.WaitGroup

	for range 16 {
		wg.Go(func() {
			if got, err := m.call("", "xclip", "-selection", "clipboard", "-o", "-t", "image/png"); err != nil || !bytes.Equal(got, image) {
				t.Errorf("one of several got %d bytes of %d, %v", len(got), len(image), err)
			}

			if types, err := m.call("", "wl-paste", "--list-types"); err != nil || string(types) != "image/png\n" {
				t.Errorf("one of several was listed %q, %v", types, err)
			}
		})
	}

	wg.Wait()
}

// A program gives up on a slow answer and kills the tool it called. The answer
// to its question arrives for nobody, and must be in nobody's way.
func TestAQuestionNobodyWaitsForIsHarmless(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	clip := filepath.Join(m.run, "box", "clip")

	req, err := os.OpenFile(filepath.Join(clip, "req"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Asked by a process that is gone, and by something that is no process.
	if _, err := req.WriteString("999999 get image/png\nnot-a-number types\n\n"); err != nil {
		t.Fatal(err)
	}

	_ = req.Close()

	began := time.Now()

	got, err := m.call("", "xclip", "-o", "-t", "image/png")
	if err != nil || !bytes.Equal(got, image) {
		t.Fatalf("after an abandoned question: %d bytes, %v", len(got), err)
	}

	if waited := time.Since(began); waited > 5*time.Second {
		t.Errorf("waited %v behind a question nobody was waiting for", waited)
	}
}

// When box goes, its end on the machine goes too, and the tools are what they
// were: the real program if there is one.
func TestTheChannelEndsWithTheSession(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	realDir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}

	real := "#!/bin/sh\necho \"the real xclip: $*\"\n"
	if err := os.WriteFile(filepath.Join(realDir, "xclip"), []byte(real), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	// While the session is open, text still goes to the real one.
	if out, err := m.call("", "xclip", "-o"); err != nil || string(out) != "the real xclip: -o\n" {
		t.Errorf("text went to %q, %v", out, err)
	}

	m.hangUp()

	select {
	case <-m.gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the machine's end is still there after box hung up")
	}

	if left, _ := filepath.Glob(filepath.Join(m.run, "box", "*")); len(left) != 0 {
		t.Errorf("left on the machine: %q", left)
	}

	out, err := m.call("", "xclip", "-selection", "clipboard", "-o", "-t", "image/png")
	if err != nil || string(out) != "the real xclip: -selection clipboard -o -t image/png\n" {
		t.Errorf("after the session the tool is %q, %v", out, err)
	}
}

// needBash skips where the machine's end cannot run: no bash, or the bash 3 of
// macOS.
func needBash(t *testing.T) {
	t.Helper()

	out, err := exec.Command("bash", "-c", `echo "${BASH_VERSINFO[0]}"`).Output()
	if err != nil || strings.TrimSpace(string(out)) < "4" {
		t.Skipf("the machine's end needs bash 4 or newer, this one says %q", strings.TrimSpace(string(out)))
	}
}

// A machine with an old bash says so at once instead of misbehaving.
func TestAnOldBashIsRefused(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}

	script := strings.Replace(paste.Server(time.Second, ""), `"${BASH_VERSINFO[0]}" -lt 4`, `3 -lt 4`, 1)

	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{"HOME=" + t.TempDir(), "XDG_RUNTIME_DIR=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}

	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "too old") {
		t.Errorf("an old bash: %v, %q", err, out)
	}
}

// A tool of the user's own under one of our names is not ours to replace.
func TestTheUsersOwnToolIsLeftAlone(t *testing.T) {
	needBash(t)

	home := t.TempDir()
	own := filepath.Join(home, paste.Bin, "xclip")

	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(own, []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	cmd := exec.Command("bash", "-c", paste.Server(time.Second, ""))
	cmd.Env = []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}
	cmd.Stdin = strings.NewReader("")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	if got, _ := os.ReadFile(own); string(got) != "#!/bin/sh\necho mine\n" {
		t.Errorf("the user's xclip is now %q", got)
	}

	// The other name was free, and is ours; a second session replaces it.
	other, err := os.ReadFile(filepath.Join(home, paste.Bin, "wl-paste"))
	if err != nil || !strings.Contains(string(other), "Put here by box.") {
		t.Errorf("wl-paste: %v", err)
	}
}

// A second copy of the script further along the PATH is not the real program:
// taking it for one, the two would call each other for ever. (It happened: the
// computer running these tests had box's own scripts in its ~/.local/bin.)
func TestAnotherCopyIsNotTheRealProgram(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)

	ours, err := os.ReadFile(filepath.Join(m.home, paste.Bin, "xclip"))
	if err != nil {
		t.Fatal(err)
	}

	realDir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(realDir, "xclip"), ours, 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	done := make(chan error, 1)

	go func() {
		// Only our two copies on the PATH: nothing real to find.
		cmd := exec.Command(filepath.Join(m.home, paste.Bin, "xclip"), "-o")
		cmd.Env = []string{
			"HOME=" + m.home, "XDG_RUNTIME_DIR=" + m.run,
			"PATH=" + filepath.Join(m.home, paste.Bin) + ":" + realDir + ":/usr/bin:/bin",
		}

		_, err := cmd.Output()
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Error("text was given by a copy of the script")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("two copies of the script are calling each other")
	}
}

// A link that died says nothing; the machine's end must not wait for ever.
func TestTheChannelEndsWhenBoxIsSilent(t *testing.T) {
	m := start(t, time.Second, time.Hour)

	select {
	case <-m.gone:
	case <-time.After(10 * time.Second):
		t.Fatal("a second of silence and the machine's end is still there")
	}
}

func TestTheChannelStaysWhileBoxIsAlive(t *testing.T) {
	m := start(t, time.Second, 100*time.Millisecond)
	m.clipboard.set(image)

	time.Sleep(2500 * time.Millisecond)

	if got, err := m.call("", "xclip", "-o", "-t", "image/png"); err != nil || !bytes.Equal(got, image) {
		t.Errorf("after two idle times: %d bytes, %v", len(got), err)
	}
}

func TestServeAnswersOnlyWhatItKnows(t *testing.T) {
	var out bytes.Buffer

	questions := strings.NewReader("types\nget image/png\nget text/plain\nget image/jpeg\nrm -rf /\n")
	if err := paste.Serve(questions, &out, &clipboard{image: []byte("PNG")}, nil, nil, time.Hour); err != nil {
		t.Fatal(err)
	}

	if want := "10\nimage/png\n3\nPNG0\n0\n0\n"; out.String() != want {
		t.Errorf("answers %q, want %q", out.String(), want)
	}

	_ = io.Discard
}

// On a computer someone sits at, their programs have a display and a clipboard
// of their own. An open session of box does not come between them: only what
// has no display, a program in the session, is answered from afar.
func TestAProgramWithADisplayKeepsItsOwnClipboard(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)
	m.clipboard.set(image)

	realDir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"xclip", "wl-paste", "wl-copy"} {
		script := "#!/bin/sh\necho \"the machine's own $*\"\n"
		if err := os.WriteFile(filepath.Join(realDir, name), []byte(script), 0o755); err != nil { //nolint:gosec // a script must be executable
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		display string
		argv    []string
		want    string
	}{
		{"DISPLAY=:0", []string{"xclip", "-selection", "clipboard", "-o", "-t", "image/png"}, "the machine's own -selection clipboard -o -t image/png\n"},
		{"DISPLAY=:0", []string{"xclip", "-selection", "clipboard"}, "the machine's own -selection clipboard\n"},
		{"WAYLAND_DISPLAY=wayland-0", []string{"wl-paste", "--type", "image/png"}, "the machine's own --type image/png\n"},
	} {
		cmd := exec.Command(filepath.Join(m.home, paste.Bin, test.argv[0]), test.argv[1:]...)
		cmd.Env = append(m.env(), test.display)
		cmd.Stdin = strings.NewReader("copied")

		if out, err := cmd.Output(); err != nil || string(out) != test.want {
			t.Errorf("%s %q: %q, %v", test.display, test.argv, out, err)
		}
	}

	// The same question from inside the session still gets the image.
	if got, err := m.call("", "xclip", "-selection", "clipboard", "-o", "-t", "image/png"); err != nil || !bytes.Equal(got, image) {
		t.Errorf("without a display: %d bytes, %v", len(got), err)
	}
}

// With no image to give from afar, the question goes on to the real program.
func TestAnEmptyClipboardPassesTheQuestionOn(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)

	realDir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}

	script := "#!/bin/sh\necho \"the machine's own $*\"\n"
	if err := os.WriteFile(filepath.Join(realDir, "xclip"), []byte(script), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	for _, kind := range []string{"TARGETS", "image/png"} {
		got, err := m.call("", "xclip", "-o", "-t", kind)
		if err != nil || string(got) != "the machine's own -o -t "+kind+"\n" {
			t.Errorf("%s: %q, %v", kind, got, err)
		}
	}

	if left, _ := filepath.Glob(filepath.Join(m.run, "box", "clip", "answer.*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

// Copying on the machine goes home through the terminal: under the names of
// both copying tools, and however each of them is given its text.
func TestACopyGoesHome(t *testing.T) {
	m := start(t, 30*time.Second, time.Hour)

	realDir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// tmux stands for the terminal here: it is handed what would be sent home.
	sent := filepath.Join(m.home, "sent")
	tmux := "#!/bin/sh\n[ \"$1 $2 $3\" = 'load-buffer -w -' ] || exit 1\ncat > " + sent + "\n"
	real := "#!/bin/sh\necho \"the machine's own $*\"\n"

	for name, script := range map[string]string{"tmux": tmux, "xclip": real, "wl-copy": real} {
		if err := os.WriteFile(filepath.Join(realDir, name), []byte(script), 0o755); err != nil { //nolint:gosec // a script must be executable
			t.Fatal(err)
		}
	}

	file := filepath.Join(m.home, "a file")
	if err := os.WriteFile(file, []byte("from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		argv  []string
		stdin string
		home  string // what is sent home; empty when it is not ours to send
		out   string
	}{
		{[]string{"xclip"}, "plain\n", "plain\n", ""},
		{[]string{"xclip", "-selection", "clipboard"}, "it's \"quoted\"\n\n", "it's \"quoted\"\n\n", ""},
		{[]string{"xclip", "-r"}, "no line feed\n", "no line feed", ""},
		{[]string{"xclip", "-sel", "clip", "-f"}, "and shown\n", "and shown\n", "and shown\n"},
		{[]string{"xclip", "-i", file}, "ignored", "from a file\n", ""},
		{[]string{"xclip", "-t", "text/plain"}, "typed\n", "typed\n", ""},
		{[]string{"wl-copy"}, "plain\n", "plain\n", ""},
		{[]string{"wl-copy", "-n"}, "no line feed\n", "no line feed", ""},
		{[]string{"wl-copy", "two", "words"}, "ignored", "two words", ""},
		{[]string{"wl-copy", "--", "-n"}, "ignored", "-n", ""},
		{[]string{"wl-copy", "--clear"}, "ignored", "", ""},
		// An image is not text: the terminal cannot carry it.
		{[]string{"xclip", "-t", "image/png"}, "PNG", "", "the machine's own -t image/png\n"},
		{[]string{"wl-copy", "--type", "image/png"}, "PNG", "", "the machine's own --type image/png\n"},
	} {
		if err := os.WriteFile(sent, []byte("nothing was sent"), 0o600); err != nil {
			t.Fatal(err)
		}

		cmd := exec.Command(filepath.Join(m.home, paste.Bin, test.argv[0]), test.argv[1:]...)
		cmd.Env = append(m.env(), "TMUX=/tmp/tmux-0/default,1,0")
		cmd.Stdin = strings.NewReader(test.stdin)

		out, err := cmd.Output()
		if err != nil || string(out) != test.out {
			t.Errorf("%q: printed %q, %v", test.argv, out, err)
		}

		want := test.home
		if test.out != "" && test.home == "" {
			want = "nothing was sent"
		}

		if got, _ := os.ReadFile(sent); string(got) != want {
			t.Errorf("%q: sent home %q, want %q", test.argv, got, want)
		}
	}
}
