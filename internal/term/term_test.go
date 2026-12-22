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

//go:build unix

package term_test

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/danilrwx/box/internal/term"
)

func same(w io.Writer) io.Writer { return w }

// go test has no terminal, so this is the path a script takes.
func TestRunWithoutATerminal(t *testing.T) {
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	defer in.Close() //nolint:errcheck // a test

	var out bytes.Buffer

	code, err := term.Run(exec.Command("sh", "-c", "echo plain; exit 3"), in, &out, same, nil)
	if err != nil || code != 3 || out.String() != "plain\n" {
		t.Errorf("Run = %d, %v, %q", code, err, out.String())
	}

	if _, err := term.Run(exec.Command("/nonexistent/box-test"), in, &out, same, nil); err == nil {
		t.Error("a command that cannot start is not an exit code")
	}
}

type upper struct{ io.Writer }

func (u upper) Write(p []byte) (int, error) { return u.Writer.Write(bytes.ToUpper(p)) }

// The whole path: a terminal of ours in front, the command behind its own
// pseudo-terminal, keys going in and the screen coming out through the filter.
func TestRunOnATerminal(t *testing.T) {
	keyboard, terminal, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}

	defer keyboard.Close() //nolint:errcheck // a test
	defer terminal.Close() //nolint:errcheck // a test

	if err := pty.Setsize(keyboard, &pty.Winsize{Rows: 33, Cols: 111}); err != nil {
		t.Fatal(err)
	}

	var (
		screen bytes.Buffer
		mu     sync.Mutex
	)

	locked := writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()

		return screen.Write(p)
	})

	// Type once the command has asked for a line.
	go func() {
		for range 200 {
			mu.Lock()
			ready := strings.Contains(screen.String(), "NAME?")
			mu.Unlock()

			if ready {
				break
			}

			time.Sleep(10 * time.Millisecond)
		}

		_, _ = keyboard.WriteString("box\r")
	}()

	cmd := exec.Command("sh", "-c", `stty size; printf 'name? '; read -r name; echo "hello $name"; exit 7`)

	code, err := term.Run(cmd, terminal, locked, func(w io.Writer) io.Writer { return upper{w} }, nil)
	if err != nil || code != 7 {
		t.Fatalf("Run = %d, %v", code, err)
	}

	mu.Lock()
	defer mu.Unlock()

	// The command saw our window size and a real terminal that echoes; all of it
	// came out through the filter.
	for _, want := range []string{"33 111", "NAME? BOX", "HELLO BOX"} {
		if !strings.Contains(screen.String(), want) {
			t.Errorf("the screen has no %q:\n%q", want, screen.String())
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// What an input filter writes is what the command reads.
func TestRunFiltersTheKeyboard(t *testing.T) {
	keyboard, terminal, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}

	defer keyboard.Close() //nolint:errcheck // a test
	defer terminal.Close() //nolint:errcheck // a test

	var (
		screen bytes.Buffer
		mu     sync.Mutex
	)

	locked := writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()

		return screen.Write(p)
	})

	go func() {
		for range 200 {
			mu.Lock()
			ready := strings.Contains(screen.String(), "NAME?")
			mu.Unlock()

			if ready {
				break
			}

			time.Sleep(10 * time.Millisecond)
		}

		_, _ = keyboard.WriteString("box\r")
	}()

	cmd := exec.Command("sh", "-c", `printf 'name? '; read -r name; echo "got $name"; exit 5`)
	pass := func(w io.Writer) io.Writer { return upper{w} }

	code, err := term.Run(cmd, terminal, locked, same, pass)
	if err != nil || code != 5 {
		t.Fatalf("Run = %d, %v", code, err)
	}

	mu.Lock()
	defer mu.Unlock()

	if !strings.Contains(screen.String(), "got BOX") {
		t.Errorf("the command did not read the filtered keys:\n%q", screen.String())
	}
}
