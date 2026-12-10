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

// Package osc takes clipboard requests out of a terminal stream.
//
// A program that wants text on the clipboard of whoever is looking at the
// terminal writes OSC 52: ESC ] 52 ; SELECTION ; BASE64 BEL (or ESC \ at the
// end). Vim, tmux and Claude Code do this over SSH. Not every terminal
// listens, so box reads the stream itself.
package osc

import (
	"bytes"
	"encoding/base64"
	"io"
)

const (
	esc = 0x1b
	bel = 0x07

	prefix = "\x1b]52;"

	// MaxSequence bounds one request, escape bytes included. Longer ones pass
	// through untouched: we do not hold a megabyte of someone's output back.
	MaxSequence = 8 << 20

	maxSelection = 16
)

type state int

const (
	ground    state = iota
	inPrefix        // matching ESC ] 5 2 ;
	selection       // the clipboard names, up to the second ;
	payload         // base64, up to BEL or ESC
	stEscape        // ESC seen in the payload; a backslash ends the sequence
)

// Filter is a writer that forwards everything to the terminal except the
// clipboard requests it handled.
type Filter struct {
	out  io.Writer
	copy func(text []byte) bool

	state state
	held  []byte // the sequence so far; written out if it turns out not to be ours
	body  int    // where the payload starts in held
	ready []byte // what this Write has for the terminal so far
	err   error
}

// NewFilter forwards to out and calls onCopy with the text of every clipboard
// request. When onCopy returns true the request is dropped from the stream;
// otherwise it travels on, for a terminal that may know what to do with it.
//
// A nil callback disables recognized OSC 52 writes.
// A request to read the clipboard ("?") is always dropped: the answer would be
// this computer's clipboard typed into the remote machine.
func NewFilter(out io.Writer, onCopy func(text []byte) bool) *Filter {
	return &Filter{out: out, copy: onCopy}
}

// Write never returns less than len(p) unless the terminal failed.
//
// The terminal gets one write for one of ours. A screen full of colours is
// hundreds of escape sequences; handing them over one by one makes a terminal
// draw half-finished frames, which the eye sees as flicker.
func (f *Filter) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		if f.state == ground {
			rest = f.passUntilEscape(rest)

			continue
		}

		if f.step(rest[0]) {
			rest = rest[1:]
		}
	}

	if f.send(); f.err != nil {
		return 0, f.err
	}

	return len(p), nil
}

// Flush writes out a sequence the stream ended in the middle of.
func (f *Filter) Flush() error {
	f.release()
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
	f.state = inPrefix

	return p[i+1:]
}

// step takes one byte of a possible sequence. It reports false when the byte
// does not belong to it: the held bytes are then released and the byte is
// looked at again from the ground.
func (f *Filter) step(b byte) bool {
	switch f.state {
	case inPrefix:
		if b != prefix[len(f.held)] {
			return f.reject()
		}

		f.held = append(f.held, b)
		if len(f.held) == len(prefix) {
			f.state = selection
		}

	case selection:
		switch {
		case b == ';':
			f.held = append(f.held, b)
			f.body = len(f.held)
			f.state = payload
		case isSelection(b) && len(f.held) < len(prefix)+maxSelection:
			f.held = append(f.held, b)
		default:
			return f.reject()
		}

	case payload:
		switch {
		case b == bel:
			f.finish(f.held[f.body:])
		case b == esc:
			f.held = append(f.held, b)
			f.state = stEscape
		case isPayload(b) && len(f.held) < MaxSequence:
			f.held = append(f.held, b)
		default:
			return f.reject()
		}

	case stEscape:
		if b != '\\' {
			return f.reject()
		}

		f.finish(f.held[f.body : len(f.held)-1])

	case ground:
	}

	return true
}

func (f *Filter) reject() bool {
	f.release()

	return false
}

func (f *Filter) release() {
	f.write(f.held)
	f.held = f.held[:0]
	f.state = ground
}

// finish handles a complete request; the terminator is not in held.
func (f *Filter) finish(encoded []byte) {
	handled := f.copy == nil || bytes.Equal(encoded, []byte("?"))

	if !handled {
		if text, ok := decode(encoded); ok {
			handled = f.copy(text)
		}
	}

	if handled {
		f.held = f.held[:0]
		f.state = ground

		return
	}

	// Not ours after all: give the terminal the sequence as it came, closed the
	// short way.
	if f.state == stEscape {
		f.held = append(f.held, '\\')
	} else {
		f.held = append(f.held, bel)
	}

	f.release()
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

func decode(encoded []byte) ([]byte, bool) {
	if len(encoded) == 0 {
		return nil, false
	}

	trimmed := bytes.TrimRight(encoded, "=")
	text := make([]byte, base64.RawStdEncoding.DecodedLen(len(trimmed)))

	n, err := base64.RawStdEncoding.Decode(text, trimmed)
	if err != nil {
		return nil, false
	}

	return text[:n], true
}

func isSelection(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}

func isPayload(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b == '+' || b == '/' || b == '=' || b == '?'
}
