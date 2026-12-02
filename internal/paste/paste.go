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
// Such a program runs xclip or wl-paste. box puts scripts under those names (and
// under wl-copy, for copying the other way) on
// the machine (Server), and they ask box over a connection of their own. Only
// images are given, and only when asked for: the text on this clipboard never
// travels, or a machine could read a copied password.
package paste

import (
	"bufio"
	_ "embed"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

//go:embed shim.sh
var shim string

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
func Server(idle time.Duration) string {
	script := strings.Replace(server, "@SHIM@", strings.TrimRight(shim, "\n"), 1)

	return strings.Replace(script, "@IDLE@", fmt.Sprint(int(idle.Seconds())), 1)
}

// Clipboard reads this computer's clipboard.
type Clipboard interface {
	// Image returns the image on the clipboard as PNG, or nothing.
	Image() []byte
}

// Serve answers the machine's questions until its end closes. in carries the
// questions, one per line; out takes "SIZE\n" and the bytes, and an empty line
// every beat while nothing is asked.
func Serve(in io.Reader, out io.Writer, clipboard Clipboard, beat time.Duration) error {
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

	questions := bufio.NewScanner(in)
	for questions.Scan() {
		answer := answer(questions.Text(), clipboard)

		mu.Lock()
		_, err := fmt.Fprintf(out, "%d\n%s", len(answer), answer)
		mu.Unlock()

		if err != nil {
			return err
		}
	}

	return questions.Err()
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
