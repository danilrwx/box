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

// Package notify brings the notifications of programs on the machine to this
// computer: a build that is done, a message that arrived.
//
// Such a program runs notify-send, and a machine reached over ssh has nobody to
// show it to. box puts a script under that name on the machine (Server), and it
// hands each notification to box over a connection of its own. What was said
// while no session was open is kept there and told as one when the next opens.
package notify

import (
	"bufio"
	_ "embed"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
)

//go:embed shim.sh
var shim string

//go:embed server.sh
var server string

// Server is the bash script that is the machine's end of the channel. It gives
// up when box has been silent for idle.
func Server(idle time.Duration) string {
	script := strings.Replace(server, "@SHIM@", strings.TrimRight(shim, "\n"), 1)

	return strings.Replace(script, "@IDLE@", strconv.Itoa(int(idle.Seconds())), 1)
}

// Notice is one notification as this computer shows it.
type Notice struct {
	// Urgency is low, normal or critical.
	Urgency string
	// App is the program that said it; may be empty.
	App string
	// Title and Body are plain text.
	Title, Body string
}

// The machine is not trusted with this computer's screen: what it says is cut
// to a length, and no more than burst notices are shown at once, one more
// every refill after that. The rest are counted and told as one.
const (
	burst    = 5
	refill   = 2 * time.Second
	maxTitle = 120
	maxBody  = 400
)

// Serve shows what the machine says until its end closes. in carries the
// machine's lines; out takes an empty line every beat, so that the machine
// knows box is there.
func Serve(in io.Reader, out io.Writer, show func(Notice), beat time.Duration) error {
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
				if _, err := io.WriteString(out, "\n"); err != nil {
					return
				}
			}
		}
	}()

	limit := limiter{tokens: burst, last: time.Now()}

	lines := bufio.NewScanner(in)
	for lines.Scan() {
		notice, ok := parse(lines.Text())
		if !ok {
			continue
		}

		if missed, allowed := limit.take(time.Now()); allowed {
			if missed > 0 {
				show(Notice{Urgency: "normal", Title: plural(missed) + " more", Body: "They came faster than they can be shown."})
			}

			show(notice)
		}
	}

	return lines.Err()
}

// limiter lets burst notices through at once and one more every refill.
type limiter struct {
	tokens, missed int
	last           time.Time
}

// take says whether a notice may be shown now, and how many were held back
// since the last one that was.
func (l *limiter) take(now time.Time) (missed int, allowed bool) {
	if earned := int(now.Sub(l.last) / refill); earned > 0 {
		l.tokens = min(burst, l.tokens+earned)
		l.last = l.last.Add(time.Duration(earned) * refill)
	}

	if l.tokens == 0 {
		l.missed++

		return 0, false
	}

	l.tokens--
	missed, l.missed = l.missed, 0

	return missed, true
}

// parse reads a line of the machine: "say URGENCY\tAPP\tTITLE\tBODY" for a
// notification, "kept COUNT\tTITLE..." for those kept while nobody was there.
func parse(line string) (Notice, bool) {
	kind, rest, _ := strings.Cut(line, " ")
	fields := strings.Split(rest, "\t")

	switch kind {
	case "say":
		if len(fields) != 4 {
			return Notice{}, false
		}

		notice := Notice{Urgency: fields[0], App: clean(fields[1], maxTitle), Title: clean(fields[2], maxTitle), Body: clean(fields[3], maxBody)}
		switch notice.Urgency {
		case "low", "critical":
		default:
			notice.Urgency = "normal"
		}

		if notice.Title == "" {
			notice.Title, notice.Body = notice.Body, ""
		}

		return notice, notice.Title != ""
	case "kept":
		count, err := strconv.Atoi(fields[0])
		if err != nil || count <= 0 {
			return Notice{}, false
		}

		last := make([]string, 0, len(fields)-1)

		for _, title := range fields[1:] {
			if title = clean(title, maxTitle); title != "" {
				last = append(last, title)
			}
		}

		return Notice{Urgency: "normal", Title: plural(count) + " while you were away", Body: clean(strings.Join(last, " · "), maxBody)}, true
	}

	return Notice{}, false
}

func plural(count int) string {
	if count == 1 {
		return "1 notification"
	}

	return fmt.Sprintf("%d notifications", count)
}

// clean makes text of what the machine sent: no control characters, one line,
// no longer than limit.
func clean(text string, limit int) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || r == ' ' || r == ' '
	}), " ")

	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit-1]) + "…"
	}

	return text
}
