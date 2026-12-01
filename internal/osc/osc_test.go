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

package osc_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/danilrwx/box/internal/osc"
)

func request(text, end string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + end
}

// run feeds input in pieces of the given size and returns what reached the
// terminal and what was copied.
func run(t *testing.T, input string, piece int, take bool) (string, []string) {
	t.Helper()

	var (
		out    bytes.Buffer
		copied []string
	)

	f := osc.NewFilter(&out, func(text []byte) bool {
		copied = append(copied, string(text))

		return take
	})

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

	return out.String(), copied
}

func TestFilter(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		output string
		copied []string
	}{
		{"plain text", "hello\r\n", "hello\r\n", nil},
		{"BEL ends a request", "a" + request("привет", "\a") + "b", "ab", []string{"привет"}},
		{"ESC backslash ends a request", "a" + request("x y", "\x1b\\") + "b", "ab", []string{"x y"}},
		{"two requests", request("one", "\a") + request("two", "\a"), "", []string{"one", "two"}},
		{"no padding", "\x1b]52;c;YQ\a", "", []string{"a"}},
		{"several selections", "\x1b]52;pc;YQ==\a", "", []string{"a"}},
		{"another OSC passes", "\x1b]0;title\a", "\x1b]0;title\a", nil},
		{"colours pass", "\x1b[31mred\x1b[0m", "\x1b[31mred\x1b[0m", nil},
		{"OSC 520 is not ours", "\x1b]520;c;YQ==\a", "\x1b]520;c;YQ==\a", nil},
		{"a read request is dropped", "a\x1b]52;c;?\ab", "ab", nil},
		{"not base64 passes", "\x1b]52;c;!!\a", "\x1b]52;c;!!\a", nil},
		{"an empty payload passes", "\x1b]52;c;\a", "\x1b]52;c;\a", nil},
		{"ESC inside starts over", "\x1b]52;c;YQ\x1b[0mz", "\x1b]52;c;YQ\x1b[0mz", nil},
		{"cut off at the end", "x\x1b]52;c;YQ", "x\x1b]52;c;YQ", nil},
		{"a lone ESC at the end", "x\x1b", "x\x1b", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// However the stream is cut, the result is the same.
			for _, piece := range []int{len(tt.input) + 1, 1, 2, 3, 7} {
				output, copied := run(t, tt.input, piece, true)
				if output != tt.output {
					t.Errorf("piece %d: output %q, want %q", piece, output, tt.output)
				}

				if strings.Join(copied, "|") != strings.Join(tt.copied, "|") {
					t.Errorf("piece %d: copied %q, want %q", piece, copied, tt.copied)
				}
			}
		})
	}
}

func TestFilterLeavesWhatNobodyTook(t *testing.T) {
	for _, end := range []string{"\a", "\x1b\\"} {
		input := "a" + request("text", end) + "b"

		output, copied := run(t, input, 3, false)
		if output != input {
			t.Errorf("output %q, want %q", output, input)
		}

		if len(copied) != 1 || copied[0] != "text" {
			t.Errorf("copied %q", copied)
		}
	}
}

func TestFilterPassesWhatIsTooLong(t *testing.T) {
	input := "\x1b]52;c;" + strings.Repeat("A", osc.MaxSequence) + "\a"

	output, copied := run(t, input, 64<<10, true)
	if output != input {
		t.Errorf("a sequence over the limit was changed: %d bytes out, %d in", len(output), len(input))
	}

	if copied != nil {
		t.Errorf("copied %d requests", len(copied))
	}
}

type counting struct{ writes int }

func (c *counting) Write(p []byte) (int, error) {
	c.writes++

	return len(p), nil
}

// A frame full of escape sequences must reach the terminal in one piece, or the
// terminal draws it half-finished.
func TestFilterWritesOnceForEachWrite(t *testing.T) {
	var out counting

	f := osc.NewFilter(&out, func([]byte) bool { return true })
	frame := strings.Repeat("\x1b[38;5;42mcell\x1b[0m", 500) + request("text", "\a") + "\x1b]0;title\a"

	for range 3 {
		if _, err := f.Write([]byte(frame)); err != nil {
			t.Fatal(err)
		}
	}

	if out.writes != 3 {
		t.Errorf("3 frames reached the terminal in %d writes", out.writes)
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("terminal is gone") }

func TestFilterReportsTheTerminalFailing(t *testing.T) {
	f := osc.NewFilter(failing{}, func([]byte) bool { return true })

	if _, err := f.Write([]byte("text")); err == nil {
		t.Fatal("no error")
	}
}

func FuzzFilter(f *testing.F) {
	f.Add("a"+request("text", "\a")+"b", 3)
	f.Add("\x1b]52;c;?\a\x1b]0;t\a", 1)
	f.Add("\x1b\x1b]52;;\x1b\\", 2)

	f.Fuzz(func(t *testing.T, input string, piece int) {
		if piece < 1 || piece > 64 {
			piece = 1
		}

		whole, wholeCopied := run(t, input, len(input)+1, true)
		cut, cutCopied := run(t, input, piece, true)

		if whole != cut || strings.Join(wholeCopied, "\x00") != strings.Join(cutCopied, "\x00") {
			t.Fatalf("cutting changed the result: %q %q against %q %q", cut, cutCopied, whole, wholeCopied)
		}

		// With nobody taking the text, nothing but read requests may disappear.
		kept, _ := run(t, input, piece, false)
		if !strings.Contains(input, "?") && kept != input {
			t.Fatalf("output %q, want the input %q", kept, input)
		}
	})
}
