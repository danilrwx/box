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

package notify_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/notify"
)

// shown is this computer's screen.
type shown struct {
	mu      sync.Mutex
	notices []notify.Notice
}

func (s *shown) show(notice notify.Notice) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.notices = append(s.notices, notice)
}

// open is this computer's browser: an address shows as a notice of its own.
func (s *shown) open(address string) {
	s.show(notify.Notice{App: "browser", Title: address})
}

// file is this computer's viewer: a file shows as a notice of its own, its
// size for a body.
func (s *shown) file(name string, content io.Reader) {
	size, _ := io.Copy(io.Discard, content)
	s.show(notify.Notice{App: "viewer", Title: name, Body: strconv.FormatInt(size, 10)})
}

func (s *shown) all() []notify.Notice {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]notify.Notice(nil), s.notices...)
}

// wait is what was shown once there are count of them.
func (s *shown) wait(t *testing.T, count int) []notify.Notice {
	t.Helper()

	for range 200 {
		if all := s.all(); len(all) >= count {
			return all
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("%d shown, %d expected: %+v", len(s.all()), count, s.all())

	return nil
}

// machine is the far end, run right here: a home and a runtime directory of
// its own. It lasts longer than a session, as a real one does.
type machine struct {
	t         *testing.T
	home, run string
}

func newMachine(t *testing.T) *machine {
	t.Helper()

	out, err := exec.Command("bash", "-c", `echo "${BASH_VERSINFO[0]}"`).Output()
	if err != nil || strings.TrimSpace(string(out)) < "4" {
		t.Skipf("the machine's end needs bash 4 or newer, this one says %q", strings.TrimSpace(string(out)))
	}

	m := &machine{t: t, home: t.TempDir(), run: t.TempDir()}

	// Whatever the computer the tests run on has installed, the machine has a
	// notify-send with nobody to tell and an xdg-open with nothing to open
	// with, and they say so the way the real ones do.
	dir := filepath.Join(m.home, "real")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, code := range map[string]string{"notify-send": "1", "xdg-open": "3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit "+code+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return m
}

func (m *machine) env(more ...string) []string {
	path := filepath.Join(m.home, ".local/bin") + ":" + filepath.Join(m.home, "real") + ":" + os.Getenv("PATH")

	return append([]string{"HOME=" + m.home, "XDG_RUNTIME_DIR=" + m.run, "PATH=" + path}, more...)
}

// session opens box's end and the machine's; the returned function closes them.
func (m *machine) session(idle time.Duration) (*shown, func()) {
	m.t.Helper()

	cmd := exec.Command("bash", "-c", notify.Server(idle, true, true, true))
	cmd.Env = m.env()
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.t.Fatal(err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		m.t.Fatal(err)
	}

	lines := bufio.NewReader(stdout)
	if line, err := lines.ReadString('\n'); err != nil || line != "ready\n" {
		m.t.Fatalf("the machine said %q, %v", line, err)
	}

	if mode, err := os.Stat(filepath.Join(m.run, "box", "notify", "req")); err != nil || mode.Mode()&os.ModeNamedPipe == 0 {
		m.t.Fatalf("the notification pipe was not available at ready: %v", err)
	}

	screen, gone := &shown{}, make(chan struct{})

	go func() {
		_ = notify.Serve(lines, stdin, notify.Home{Show: screen.show, Open: screen.open, File: screen.file}, nil, 100*time.Millisecond)
		_ = cmd.Wait()

		close(gone)
	}()

	var once sync.Once

	end := func() {
		once.Do(func() {
			_ = stdin.Close()

			<-gone
		})
	}

	m.t.Cleanup(end)

	// The shims may write once the name is there.
	for range 200 {
		if _, err := os.Stat(filepath.Join(m.run, "box/notify/req")); err == nil {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	return screen, end
}

// send is a program on the machine calling notify-send.
func (m *machine) send(env []string, args ...string) {
	m.t.Helper()

	cmd := exec.Command(filepath.Join(m.home, ".local/bin/notify-send"), args...)
	cmd.Env = m.env(env...)

	if out, err := cmd.CombinedOutput(); err != nil {
		m.t.Fatalf("notify-send %q: %v: %s", args, err, out)
	}
}

// real puts a notify-send of the machine's own behind ours; it writes what it
// was called with into a file and exits with code.
func (m *machine) real(code string) string {
	m.t.Helper()

	log := filepath.Join(m.home, "real.log")
	dir := filepath.Join(m.home, "real")

	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.t.Fatal(err)
	}

	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\nexit " + code + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o755); err != nil {
		m.t.Fatal(err)
	}

	return log
}

func TestANotificationIsShownOnThisComputer(t *testing.T) {
	m := newMachine(t)
	screen, _ := m.session(time.Minute)

	m.send(nil, "--app-name=Loop TUI", "-u", "critical", "-t", "5000", "-i", "mail", "--", "Anna in #dev", "the build\tis <b>red</b>\nagain")
	m.send(nil, "-a", "make", "done")

	want := []notify.Notice{
		{Urgency: "critical", App: "Loop TUI", Title: "Anna in #dev", Body: "the build is <b>red</b> again"},
		{Urgency: "normal", App: "make", Title: "done"},
	}
	if got := screen.wait(t, 2); !reflect.DeepEqual(got, want) {
		t.Errorf("shown %+v\n want %+v", got, want)
	}
}

func TestWhatWasSaidWhileAwayIsToldAsOne(t *testing.T) {
	m := newMachine(t)

	// A first session puts the shim there and goes.
	_, end := m.session(time.Minute)
	end()

	for _, title := range []string{"one", "two", "three", "four"} {
		m.send(nil, "-a", "build", title, "a body that is not repeated")
	}

	screen, end := m.session(time.Minute)

	want := []notify.Notice{{Urgency: "normal", Title: "4 notifications while you were away", Body: "build: two · build: three · build: four"}}
	if got := screen.wait(t, 1); !reflect.DeepEqual(got, want) {
		t.Errorf("shown %+v\n want %+v", got, want)
	}

	end()

	// Told once.
	screen, _ = m.session(time.Minute)

	m.send(nil, "now")

	if got := screen.wait(t, 1); got[0].Title != "now" {
		t.Errorf("told again: %+v", got)
	}
}

func TestAMachineThatCanSayItItselfDoes(t *testing.T) {
	m := newMachine(t)
	log := m.real("0")

	_, end := m.session(time.Minute)
	end()

	// Nobody is there: the machine's own notify-send has it, and nothing is kept.
	m.send(nil, "-a", "make", "done")

	// Someone sits at the machine: theirs, session or not.
	screen, _ := m.session(time.Minute)

	m.send([]string{"WAYLAND_DISPLAY=wayland-0"}, "for the one at the desk")
	m.send([]string{"WAYLAND_DISPLAY=" + filepath.Join(m.run, "box", "clip", "wayland")}, "for the one who came from afar")

	if got := screen.wait(t, 1); len(got) != 1 || got[0].Title != "for the one who came from afar" {
		t.Errorf("shown %+v", got)
	}

	said, _ := os.ReadFile(log)
	if string(said) != "-a make done\nfor the one at the desk\n" {
		t.Errorf("the machine's own notify-send got %q", said)
	}
}

func TestAnotherNotifySendOfTheUsersOwnIsLeftAlone(t *testing.T) {
	m := newMachine(t)

	own := filepath.Join(m.home, ".local/bin/notify-send")
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(own, []byte("#!/bin/sh\n# mine\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	m.session(time.Minute)

	if text, _ := os.ReadFile(own); string(text) != "#!/bin/sh\n# mine\n" {
		t.Errorf("replaced: %q", text)
	}
}

func TestTheChannelEndsWhenBoxIsSilent(t *testing.T) {
	m := newMachine(t)

	cmd := exec.Command("bash", "-c", notify.Server(2*time.Second, true, false, false))
	cmd.Env = m.env()

	// A pipe nobody writes to: box is there and silent.
	silent, hold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = hold.Close() }()
	defer func() { _ = silent.Close() }()

	cmd.Stdin = silent

	began := time.Now()

	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}

	if took := time.Since(began); took > 15*time.Second {
		t.Errorf("gone only after %v", took)
	}

	if _, err := os.Lstat(filepath.Join(m.run, "box/notify")); err == nil {
		t.Error("the name is still there")
	}
}

func TestTooManyAtOnceAreToldAsOne(t *testing.T) {
	var lines strings.Builder

	for range 40 {
		lines.WriteString("say normal\tloop\thello\t\n")
	}

	lines.WriteString("nonsense\nsay too\tfew\n")

	screen := &shown{}
	if err := notify.Serve(strings.NewReader(lines.String()), io.Discard, notify.Home{Show: screen.show}, nil, time.Hour); err != nil {
		t.Fatal(err)
	}

	if got := screen.all(); len(got) != 5 {
		t.Fatalf("%d shown at once", len(got))
	}

	// After a pause the next one is shown, with a word about those that were not.
	in, out := io.Pipe()
	screen = &shown{}
	done := make(chan struct{})

	go func() {
		_ = notify.Serve(in, io.Discard, notify.Home{Show: screen.show}, nil, time.Hour)

		close(done)
	}()

	for range 8 {
		_, _ = io.WriteString(out, "say normal\tloop\thello\t\n")
	}

	time.Sleep(2200 * time.Millisecond)

	_, _ = io.WriteString(out, "say normal\tloop\tlater\t\n")
	_ = out.Close()

	<-done

	got := screen.all()
	if len(got) != 7 || got[5].Title != "3 notifications more" || got[6].Title != "later" {
		t.Errorf("shown %+v", got)
	}
}

func TestWhatTheMachineSaysIsMadeText(t *testing.T) {
	long := strings.Repeat("я", 500)
	line := "say loud\t\x1b[31mred\x07\tti\x00tle " + long + "\tbody next\n"

	screen := &shown{}
	if err := notify.Serve(strings.NewReader(line), io.Discard, notify.Home{Show: screen.show}, nil, time.Hour); err != nil {
		t.Fatal(err)
	}

	got := screen.all()
	if len(got) != 1 {
		t.Fatalf("shown %+v", got)
	}

	notice := got[0]
	if notice.Urgency != "normal" || notice.App != "[31mred" || notice.Body != "body next" {
		t.Errorf("shown %+v", notice)
	}

	if title := []rune(notice.Title); len(title) != 120 || !strings.HasPrefix(notice.Title, "ti tle я") || title[119] != '…' {
		t.Errorf("title %q", notice.Title)
	}
}

// call is a program on the machine calling one of our scripts; it returns the
// exit code.
func (m *machine) call(env []string, name string, args ...string) int {
	m.t.Helper()

	cmd := exec.Command(filepath.Join(m.home, ".local/bin", name), args...)
	cmd.Env = m.env(env...)

	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}

		m.t.Fatal(err)
	}

	return 0
}

func TestAWebAddressIsOpenedOnThisComputer(t *testing.T) {
	m := newMachine(t)
	screen, end := m.session(time.Minute)

	clipboard := "WAYLAND_DISPLAY=" + filepath.Join(m.run, "box", "clip", "wayland")
	if code := m.call([]string{clipboard}, "xdg-open", "https://example.org/a?b=1&c=2"); code != 0 {
		t.Fatalf("exit %d", code)
	}

	want := []notify.Notice{{App: "browser", Title: "https://example.org/a?b=1&c=2"}}
	if got := screen.wait(t, 1); !reflect.DeepEqual(got, want) {
		t.Errorf("opened %+v", got)
	}

	// Not a web address, a display on the machine, no session: the machine's
	// own xdg-open has it.
	for name, call := range map[string]func() int{
		"a file":         func() int { return m.call(nil, "xdg-open", "/etc/passwd") },
		"another scheme": func() int { return m.call(nil, "xdg-open", "file:///etc/passwd") },
		"a display":      func() int { return m.call([]string{"DISPLAY=:0"}, "xdg-open", "https://example.org/") },
		"a Wayland display": func() int {
			return m.call([]string{"WAYLAND_DISPLAY=wayland-0"}, "xdg-open", "https://example.org/")
		},
	} {
		if code := call(); code != 3 {
			t.Errorf("%s: exit %d", name, code)
		}
	}

	end()

	if code := m.call(nil, "xdg-open", "https://example.org/"); code != 3 {
		t.Errorf("without a session: exit %d", code)
	}

	if got := screen.all(); len(got) != 1 {
		t.Errorf("opened %+v", got)
	}
}

// Whatever the machine's end says, only a web address is opened, and not many
// at once.
func TestOnlyWebAddressesAndNotAFlood(t *testing.T) {
	asked := []string{
		"open file:///etc/passwd", "open javascript:alert(1)", "open x-apple.systempreferences:x", "open https://",
		"open https://user:secret@example.org/", "open https://example.org/ --args", "open https://example.org/\x1b[0m",
		"open https://example.org/1", "open http://example.org/2", "open https://example.org/3", "open https://example.org/4",
	}

	screen := &shown{}
	if err := notify.Serve(strings.NewReader(strings.Join(asked, "\n")+"\n"), io.Discard, notify.Home{Open: screen.open}, nil, time.Hour); err != nil {
		t.Fatal(err)
	}

	var opened []string
	for _, notice := range screen.all() {
		opened = append(opened, notice.Title)
	}

	if want := []string{"https://example.org/1", "http://example.org/2", "https://example.org/3"}; !reflect.DeepEqual(opened, want) {
		t.Errorf("opened %q", opened)
	}
}

func TestOnlyTheScriptsOfTheSessionArePutThere(t *testing.T) {
	m := newMachine(t)

	cmd := exec.Command("bash", "-c", notify.Server(time.Minute, true, false, false))
	cmd.Env = m.env()

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the machine said %q, %v", line, err)
	}

	_ = stdin.Close()
	_ = cmd.Wait()

	if _, err := os.Stat(filepath.Join(m.home, ".local/bin/notify-send")); err != nil {
		t.Error("no notify-send")
	}

	if _, err := os.Stat(filepath.Join(m.home, ".local/bin/xdg-open")); err == nil {
		t.Error("xdg-open was put there for a session without links")
	}
}

func TestAPictureIsSentHomeAndWhatComesAfterStillArrives(t *testing.T) {
	m := newMachine(t)
	screen, _ := m.session(time.Minute)

	// Every byte, the zero and the line feeds included, and a name with a space.
	picture := filepath.Join(m.home, "My Photo.JPG")
	if err := os.WriteFile(picture, append([]byte("\xff\xd8\xff"), bytes.Repeat([]byte("pixel\n\x00"), 300000)...), 0o600); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(m.home, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	if code := m.call(nil, "xdg-open", "file://"+picture); code != 0 {
		t.Fatalf("exit %d", code)
	}

	// Not a picture: the machine's own xdg-open has it.
	if code := m.call(nil, "xdg-open", script); code != 3 {
		t.Errorf("a script: exit %d", code)
	}

	m.send(nil, "after the picture")

	want := []notify.Notice{
		{App: "viewer", Title: "My Photo.jpg", Body: "2100003"},
		{Urgency: "normal", Title: "after the picture"},
	}
	if got := screen.wait(t, 2); !reflect.DeepEqual(got, want) {
		t.Errorf("shown %+v", got)
	}
}

// The machine's end is not taken at its word: a file of a kind that is not
// opened is read past and left, and one that says no size ends the channel.
func TestOnlyMediaIsOpenedWhateverTheMachineSends(t *testing.T) {
	stream := "file 5 run.command\n12345" + "file 8 ../../.ssh/x.png\n\x89PNG\r\n\x1a\n" + "file 2 page.html\n<>" + "say normal\t\tstill here\t\n"

	screen := &shown{}
	if err := notify.Serve(strings.NewReader(stream), io.Discard, notify.Home{Show: screen.show, File: screen.file}, nil, time.Hour); err != nil {
		t.Fatal(err)
	}

	want := []notify.Notice{{App: "viewer", Title: "_.._.ssh_x.png", Body: "8"}, {Urgency: "normal", Title: "still here"}}
	if got := screen.all(); !reflect.DeepEqual(got, want) {
		t.Errorf("shown %+v", got)
	}

	for _, header := range []string{"file -1 a.png\n", "file many a.png\n", "file 99999999999999 a.png\n"} {
		if err := notify.Serve(strings.NewReader(header+"say normal\t\tlost\t\n"), io.Discard, notify.Home{Show: screen.show, File: screen.file}, nil, time.Hour); err == nil {
			t.Errorf("%q was read on from", header)
		}
	}

	for name, want := range map[string]string{"photo.JPEG": "photo.jpeg", ".hidden.png": "hidden.png", "-rf.mp4": "rf.mp4", "a/b\\c:d.pdf": "a_b_c_d.pdf"} {
		if got, ok := notify.MediaName(name); !ok || got != want {
			t.Errorf("%q kept as %q", name, got)
		}
	}

	for _, name := range []string{"x", "x.", ".png", "x.sh", "x.png.app", "x.svg", "x.webloc"} {
		if got, ok := notify.MediaName(name); ok {
			t.Errorf("%q kept as %q", name, got)
		}
	}
}

func TestIncompleteFramesAreRejected(t *testing.T) {
	for _, input := range []string{
		strings.Repeat("x", 4096) + "\n",
		"file 8 photo.png\nshort",
	} {
		if err := notify.Serve(strings.NewReader(input), io.Discard, notify.Home{}, nil, time.Hour); err == nil {
			t.Error("accepted an invalid frame")
		}
	}
}

func TestMediaNeedsASignatureMatchingItsName(t *testing.T) {
	input := "file 10 picture.png\nplain text"

	home := notify.Home{File: func(_ string, _ io.Reader) { t.Error("received a file with the wrong signature") }}
	if err := notify.Serve(strings.NewReader(input), io.Discard, home, nil, time.Hour); err != nil {
		t.Fatal(err)
	}
}
