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

// Package drop carries a file dragged onto the terminal to the machine: the
// terminal inserts the path of the file, box puts the file on the machine and
// the path becomes the one there.
package drop

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danilrwx/box/internal/shell"
)

const (
	esc = 0x1b

	// opening and closing are the markers a terminal puts around pasted text
	// when the program on the other side has asked for bracketed paste. A file
	// dropped on the window arrives as such a paste.
	opening = "\x1b[200~"
	closing = "\x1b[201~"

	// Wait briefly for a split opening marker without holding an Esc key
	// until the next keypress. Once the marker is complete, this limit no
	// longer applies.
	openingTimeout = 25 * time.Millisecond

	// MaxFile is the largest file taken: it is read into memory to be sent.
	MaxFile = 64 << 20
	// MaxPaste bounds the text held back while it is looked at. Longer pastes
	// pass through untouched.
	MaxPaste = 1 << 20
)

type state int

const (
	ground  state = iota
	guess         // held is the start of the opening marker
	pasting       // held is the text of the paste so far
	passing       // too long to look at: held is a tail that may be the closing marker
)

// Filter is a writer that forwards the keyboard to the session, except a
// bracketed paste made of paths of local files: they are given to keep, which
// puts them on the machine, and the paste carries the paths there instead.
type Filter struct {
	out  io.Writer
	keep func(local string) (string, error)
	fail func(error)

	mu    sync.Mutex // serializes writes and the opening marker timeout
	timer *time.Timer
	state state
	held  []byte // the marker looked for, or the paste, or the tail of a long one
	ready []byte // what is on its way to the session
	err   error
}

// NewFilter forwards to out and calls keep with the local path of every file
// dropped on the terminal; the path it answers is written into the paste
// instead. When keep fails, failed is told and the paste goes through as it
// came.
func NewFilter(out io.Writer, keep func(local string) (string, error), failed func(error)) *Filter {
	return &Filter{out: out, keep: keep, fail: failed}
}

// Write never returns less than len(p) unless the session failed.
func (f *Filter) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if len(p) > 0 {
		f.stopTimer()
	}

	for rest := p; len(rest) > 0; {
		if f.state == ground {
			rest = f.passUntilEscape(rest)

			continue
		}

		f.step(rest[0])
		rest = rest[1:]
	}

	if f.send(); f.err != nil {
		return 0, f.err
	}

	if f.state == guess && f.timer == nil {
		f.waitForOpening()
	}

	return len(p), nil
}

// waitForOpening starts the inter-byte timeout with mu held.
func (f *Filter) waitForOpening() {
	var timer *time.Timer

	timer = time.AfterFunc(openingTimeout, func() {
		f.mu.Lock()
		defer f.mu.Unlock()

		// Stop may have lost to a callback already waiting for the lock.
		if f.timer != timer {
			return
		}

		f.timer = nil
		f.releaseGuess()
		f.send()
	})
	f.timer = timer
}

func (f *Filter) stopTimer() {
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
}

func (f *Filter) releaseGuess() {
	f.write(f.held)
	f.held = f.held[:0]
	f.state = ground
}

// Flush writes out what the stream ended in the middle of.
func (f *Filter) Flush() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.stopTimer()

	switch f.state {
	case guess:
		f.write(f.held)
	case pasting:
		f.write([]byte(opening))
		f.write(f.held)
	case passing:
		f.write(f.held)
	case ground:
	}

	f.held = f.held[:0]
	f.state = ground

	f.send()

	return f.err
}

func (f *Filter) passUntilEscape(p []byte) []byte {
	i := bytes.IndexByte(p, esc)
	if i < 0 {
		f.write(p)

		return nil
	}

	f.write(p[:i])
	f.held = append(f.held[:0], esc)
	f.state = guess

	return p[i+1:]
}

// step takes one byte of a marker or of a paste.
func (f *Filter) step(b byte) {
	switch f.state {
	case ground:
		if b == esc {
			f.held = append(f.held[:0], esc)
			f.state = guess

			return
		}

		f.ready = append(f.ready, b)

	case guess:
		if b != opening[len(f.held)] {
			f.releaseGuess()
			f.step(b)

			return
		}

		f.held = append(f.held, b)
		if len(f.held) == len(opening) {
			f.held = f.held[:0]
			f.state = pasting
		}

	case pasting:
		f.held = append(f.held, b)

		switch {
		case bytes.HasSuffix(f.held, []byte(closing)):
			f.finish()
		case len(f.held) > MaxPaste:
			// Not held any more: what is there goes out, and the rest is
			// passed on while the closing marker is looked for.
			f.write([]byte(opening))
			f.write(f.held)
			f.held = f.held[:0]
			f.state = passing
		}

	case passing:
		f.held = append(f.held, b)

		switch {
		case bytes.HasSuffix(f.held, []byte(closing)):
			f.write(f.held)
			f.held = f.held[:0]
			f.state = ground
		case len(f.held) >= len(closing):
			// Only a possible start of the closing marker stays behind.
			tail := len(closing) - 1
			f.write(f.held[:len(f.held)-tail])
			f.held = append(f.held[:0], f.held[len(f.held)-tail:]...)
		}
	}
}

// finish handles a complete paste: its text is in held, closed by the marker.
func (f *Filter) finish() {
	text := string(f.held[:len(f.held)-len(closing)])

	if files := Files(text); len(files) > 0 && f.keep != nil {
		if words, err := f.carry(files); err == nil {
			text = strings.Join(words, " ")
		} else if f.fail != nil {
			f.fail(err)
		}
	}

	f.write([]byte(opening))
	f.write([]byte(text))
	f.write([]byte(closing))

	f.held = f.held[:0]
	f.state = ground
}

// carry puts every file on the machine and answers the words for the paste:
// the paths there, safe for a shell to read.
func (f *Filter) carry(files []string) ([]string, error) {
	words := make([]string, len(files))

	for i, file := range files {
		path, err := f.keep(file)
		if err != nil {
			return nil, err
		}

		if path == "" {
			return nil, errors.New("the machine did not say where the file went")
		}

		words[i] = word(path)
	}

	return words, nil
}

func (f *Filter) write(p []byte) {
	f.ready = append(f.ready, p...)
}

func (f *Filter) send() {
	if len(f.ready) > 0 && f.err == nil {
		_, f.err = f.out.Write(f.ready)
	}

	f.ready = f.ready[:0]
}

// Files answers the local files a paste names when the whole of it is a list
// of regular files that exist on this computer: what a terminal inserts when
// a file is dropped on its window. Nothing when the text is anything else: a
// command, a word, a path that is not a file here.
func Files(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	// A single path with a space in it may come unquoted.
	if file, ok := local(trimmed); ok {
		return []string{file}
	}

	names, ok := split(trimmed)
	if !ok || len(names) == 0 {
		return nil
	}

	files := make([]string, 0, len(names))

	for _, name := range names {
		file, ok := local(name)
		if !ok {
			return nil
		}

		files = append(files, file)
	}

	return files
}

// local answers the plain path of a word naming a regular file that fits on
// the machine, taking a file:// address if that is how the terminal wrote it.
func local(name string) (string, bool) {
	path := name

	if rest, ok := strings.CutPrefix(name, "file://"); ok {
		if !strings.HasPrefix(rest, "/") {
			return "", false
		}

		unescaped, err := url.PathUnescape(rest)
		if err != nil {
			return "", false
		}

		path = unescaped
	}

	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return "", false
	}

	return path, true
}

// split breaks text into words as a shell would read them: quoted text and
// backslash-escaped characters stay in their word. It reports false for a
// quote that does not close.
func split(text string) ([]string, bool) {
	var (
		words []string
		word  strings.Builder
		in    bool
	)

	finish := func() {
		if in {
			words = append(words, word.String())
			word.Reset()

			in = false
		}
	}

	for i := 0; i < len(text); {
		switch c := text[i]; c {
		case ' ', '\t', '\n', '\r':
			finish()

			i++

		case '\\':
			if i+1 >= len(text) {
				return nil, false
			}

			word.WriteByte(text[i+1])

			in = true
			i += 2

		case '\'', '"':
			quote := c

			i++
			closed := false

			for i < len(text) {
				if text[i] == quote {
					closed = true

					i++

					break
				}

				if text[i] == '\\' && quote == '"' {
					if i+1 >= len(text) {
						return nil, false
					}

					word.WriteByte(text[i+1])

					in = true
					i += 2

					continue
				}

				word.WriteByte(text[i])

				in = true
				i++
			}

			if !closed {
				return nil, false
			}

		default:
			word.WriteByte(c)

			in = true
			i++
		}
	}

	finish()

	return words, true
}

// word makes a path one shell word the way a terminal escapes a dropped path:
// a backslash before everything that is not plainly a name.
func word(path string) string {
	if strings.ContainsAny(path, "\n\r") {
		return shell.Quote(path)
	}

	var b strings.Builder

	for _, r := range path {
		if r >= utf8.RuneSelf || unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("@%+=:,./-_", r) {
			b.WriteRune(r)

			continue
		}

		b.WriteByte('\\')
		b.WriteRune(r)
	}

	return b.String()
}
