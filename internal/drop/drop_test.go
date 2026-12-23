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

package drop_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danilrwx/box/internal/drop"
)

func pasted(text string) string { return "\x1b[200~" + text + "\x1b[201~" }

// run feeds input in pieces of the given size and returns what the session
// received, the files keep was asked for and what failed.
func run(t *testing.T, input string, piece int, keep func(string) (string, error)) (string, []string, []error) {
	t.Helper()

	var (
		out    bytes.Buffer
		kept   []string
		failed []error
	)

	if keep == nil {
		keep = func(local string) (string, error) { return "/remote/" + filepath.Base(local), nil }
	}

	f := drop.NewFilter(&out, func(local string) (string, error) {
		kept = append(kept, local)

		return keep(local)
	}, func(err error) { failed = append(failed, err) })

	for rest := input; len(rest) > 0; {
		n := min(piece, len(rest))

		if written, err := f.Write([]byte(rest[:n])); err != nil || written != n {
			t.Fatalf("Write = %d, %v", written, err)
		}

		rest = rest[n:]
	}

	if err := f.Flush(); err != nil {
		t.Fatal(err)
	}

	return out.String(), kept, failed
}

func TestFilter(t *testing.T) {
	dir := t.TempDir()

	write := func(name, content string) string {
		path := filepath.Join(dir, name)

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		return path
	}

	file := write("a.txt", "one")
	spaced := write("with space.txt", "two")
	ежик := write("ёж.txt", "three")

	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}

	folder := filepath.Join(dir, "folder")
	big := write("big.bin", "")

	if err := os.Truncate(big, drop.MaxFile+1); err != nil {
		t.Fatal(err)
	}

	quoted := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

	tests := []struct {
		name   string
		input  string
		output string
		kept   []string
	}{
		{"plain keys pass", "hello\r\n", "hello\r\n", nil},
		{"a paste of words passes", pasted("hello world"), pasted("hello world"), nil},
		{"a paste that is not a file passes", pasted(file + " more"), pasted(file + " more"), nil},
		{"a path outside a paste is just typed", file, file, nil},
		{"one file", pasted(file), pasted("/remote/a.txt"), []string{file}},
		{"a name with a space comes unquoted", pasted(spaced), pasted(`/remote/with\ space.txt`), []string{spaced}},
		{"a name with a space escapes", pasted(strings.ReplaceAll(spaced, " ", `\ `)), pasted(`/remote/with\ space.txt`), []string{spaced}},
		{"a name with a space is quoted", pasted(quoted(spaced)), pasted(`/remote/with\ space.txt`), []string{spaced}},
		{"a name with a space is double-quoted", pasted(`"` + spaced + `"`), pasted(`/remote/with\ space.txt`), []string{spaced}},
		{"a file address", pasted("file://" + file), pasted("/remote/a.txt"), []string{file}},
		{"an escaped file address", pasted("file://" + strings.ReplaceAll(spaced, " ", "%20")), pasted(`/remote/with\ space.txt`), []string{spaced}},
		{"two files", pasted(file + " " + quoted(spaced)), pasted(`/remote/a.txt /remote/with\ space.txt`), []string{file, spaced}},
		{"two files on two lines", pasted(file + "\n" + quoted(spaced) + "\n"), pasted(`/remote/a.txt /remote/with\ space.txt`), []string{file, spaced}},
		{"a free space between two files is not a drop", pasted(file + " " + spaced), pasted(file + " " + spaced), nil},
		{"another alphabet", pasted(ежик), pasted("/remote/ёж.txt"), []string{ежик}},
		{"a path that is not here passes", pasted(dir + "/gone.txt"), pasted(dir + "/gone.txt"), nil},
		{"a folder is not a file", pasted(folder), pasted(folder), nil},
		{"a file too large passes", pasted(big), pasted(big), nil},
		{"a command with a file passes", pasted("cat " + file), pasted("cat " + file), nil},
		{"an open quote passes", pasted("'" + file), pasted("'" + file), nil},
		{"colours pass", "\x1b[31mred\x1b[0m", "\x1b[31mred\x1b[0m", nil},
		{"an opening marker cut off", "x\x1b[200", "x\x1b[200", nil},
		{"a paste cut off", "x" + "\x1b[200~hello", "x" + "\x1b[200~hello", nil},
		{"an escape inside a name", pasted(dir + "/a\x1b[0mb"), pasted(dir + "/a\x1b[0mb"), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// However the stream is cut, the result is the same.
			for _, piece := range []int{len(tt.input) + 1, 1, 2, 3, 7} {
				output, kept, failed := run(t, tt.input, piece, nil)
				if output != tt.output {
					t.Errorf("piece %d: output %q, want %q", piece, output, tt.output)
				}

				if strings.Join(kept, "|") != strings.Join(tt.kept, "|") {
					t.Errorf("piece %d: kept %q, want %q", piece, kept, tt.kept)
				}

				if len(failed) != 0 {
					t.Errorf("piece %d: failed %q", piece, failed)
				}
			}
		})
	}
}

// The path written into the paste must be one word for a shell.
func TestTheMachinePathIsOneWord(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")

	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, remote := range []string{"/remote/my file.txt", "/remote/it's here.txt", "/remote/a$b;c.txt", "/remote/ёж.txt"} {
		keep := func(string) (string, error) { return remote, nil }

		output, _, _ := run(t, pasted(file), 3, keep)
		word := strings.TrimSuffix(strings.TrimPrefix(output, "\x1b[200~"), "\x1b[201~")

		got, err := exec.Command("sh", "-c", "printf %s "+word).Output()
		if err != nil || string(got) != remote {
			t.Errorf("the shell read %q, %v; want %q", got, err, remote)
		}
	}
}

// A failure to put the file on the machine leaves the paste as it came and is
// said out loud.
func TestAFailureLeavesThePaste(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")

	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("no room")
	keep := func(string) (string, error) { return "", boom }

	output, kept, failed := run(t, pasted(file), 1, keep)
	if output != pasted(file) {
		t.Errorf("output %q", output)
	}

	if len(kept) != 1 || len(failed) != 1 || !errors.Is(failed[0], boom) {
		t.Errorf("kept %q, failed %q", kept, failed)
	}
}

// A paste too long to look at goes through as it is; the filter still works
// after it.
func TestALongPastePassesAndTheNextWorks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")

	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	long := pasted(strings.Repeat("x", drop.MaxPaste+100))
	input := long + "ok" + pasted(file)

	output, kept, _ := run(t, input, 4096, nil)
	if output != long+"ok"+pasted("/remote/a.txt") {
		t.Errorf("output has %d bytes, want %d", len(output), len(long)+len("ok")+len(pasted("/remote/a.txt")))
	}

	if len(kept) != 1 || kept[0] != file {
		t.Errorf("kept %q", kept)
	}
}

// What is not a paste is on its way at once: typing does not wait for the
// end of anything.
func TestKeysAreNotHeld(t *testing.T) {
	var out bytes.Buffer

	f := drop.NewFilter(&out, nil, nil)
	if _, err := f.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}

	if out.String() != "ls\r" {
		t.Errorf("out %q", out.String())
	}
}

type chunks chan string

func (out chunks) Write(p []byte) (int, error) {
	out <- string(p)

	return len(p), nil
}

func TestOpeningPrefixPassesWithoutMoreInput(t *testing.T) {
	for _, prefix := range []string{"\x1b", "\x1b[200"} {
		t.Run(prefix, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := make(chunks, 2)
				f := drop.NewFilter(out, nil, nil)

				if _, err := io.WriteString(f, prefix); err != nil {
					t.Fatal(err)
				}

				select {
				case got := <-out:
					t.Fatalf("before timeout: got %q, want no output", got)
				default:
				}

				select {
				case got := <-out:
					if got != prefix {
						t.Errorf("without more input: got %q, want %q", got, prefix)
					}
				case <-time.After(100 * time.Millisecond):
					t.Fatal("opening prefix stayed buffered without more input")
				}
			})
		})
	}
}

func TestSplitOpeningMarkerStillCarriesFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer

		f := drop.NewFilter(&out, func(string) (string, error) { return "/remote/a.txt", nil }, nil)
		write := func(s string) {
			t.Helper()

			if _, err := f.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
		}

		write("\x1b")
		time.Sleep(time.Millisecond)
		write("[200~" + file)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()

		if got := out.String(); got != "" {
			t.Fatalf("before closing marker: got %q, want no output", got)
		}

		write("\x1b[201~")

		if got, want := out.String(), pasted("/remote/a.txt"); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}
