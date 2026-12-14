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

// Package paste brings an image from this computer's clipboard to a program on
// the machine that asks for one: Ctrl+V with a screenshot in a coding agent.
//
// Programs can use the xclip and wl-paste scripts installed by Server or the
// private Wayland socket on Linux. A tmux pane can also request PNGs over
// OSC 5522. All paths use the same connection to box.
package paste

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danilrwx/box/internal/shell"
)

//go:embed shim.sh
var shim string

//go:embed wayland.py
var wayland string

//go:embed tmux.py
var tmux string

//go:embed server.sh
var server string

// Bin is where the shims are put on the machine, relative to the home: the
// directory that a login shell's profile puts on the PATH ahead of the
// system's on Debian and Ubuntu, and that most people's own setup does too.
// Changing the PATH of a session instead does not hold: the login shell of
// every new tmux pane starts it over.
const Bin = ".local/bin"

// Server is the bash script that is the machine's end of the channel. It gives
// up when box has been silent for idle.
func Server(idle time.Duration, tmuxSession string) string {
	script := strings.Replace(server, "@SHIM@", strings.TrimRight(shim, "\n"), 1)
	script = strings.Replace(script, "@WAYLAND@", strings.TrimRight(wayland, "\n"), 1)
	script = strings.Replace(script, "@TMUX_BRIDGE@", strings.TrimRight(tmux, "\n"), 1)
	script = strings.Replace(script, "@TMUX_SESSION@", shell.Quote(tmuxSession), 1)

	return strings.Replace(script, "@IDLE@", fmt.Sprint(int(idle.Seconds())), 1)
}

// Clipboard reads this computer's clipboard.
type Clipboard interface {
	// Image returns the image on the clipboard as PNG, or nothing.
	Image() []byte
}

// Keep this in sync with MAX_COPY_BYTES in wayland.py.
const maxCopyBytes = 8 << 20

// Serve answers the machine's requests until its end closes. Copy requests
// carry bytes after the header. Image requests receive "SIZE\n" and the image
// bytes. The machine acknowledges each heartbeat with a pong.
func Serve(in io.Reader, out io.Writer, clipboard Clipboard, copyText func([]byte) bool, pong func(), beat time.Duration) error {
	var mu sync.Mutex // an answer and a heartbeat must not interleave

	done := make(chan struct{})
	defer close(done)

	go func() {
		ticker := time.NewTicker(beat)
		defer ticker.Stop()

		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				mu.Lock()
				_, err := io.WriteString(out, "\n")
				mu.Unlock()

				if err != nil {
					return
				}
			}
		}
	}()

	questions := bufio.NewReader(in)
	for {
		line, err := questions.ReadSlice('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return nil
		}

		if err != nil {
			return err
		}

		question := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if question == "pong" {
			if pong != nil {
				pong()
			}

			continue
		}

		if length, ok := strings.CutPrefix(question, "copy "); ok {
			size, err := strconv.Atoi(length)
			if err != nil || size < 0 || size > maxCopyBytes {
				return errors.New("invalid clipboard payload size")
			}

			data := make([]byte, size)
			if _, err := io.ReadFull(questions, data); err != nil {
				return err
			}

			if copyText != nil && utf8.Valid(data) {
				copyText(data)
			}

			continue
		}

		answer := answer(question, clipboard)

		mu.Lock()
		_, err = fmt.Fprintf(out, "%d\n%s", len(answer), answer)
		mu.Unlock()

		if err != nil {
			return err
		}
	}
}

// answer is what a shim gets: the types on offer, or the image itself. Nothing
// for anything else, text above all.
func answer(question string, clipboard Clipboard) []byte {
	switch question {
	case "types":
		if len(clipboard.Image()) > 0 {
			return []byte("image/png\n")
		}
	case "get image/png":
		return clipboard.Image()
	}

	return nil
}
