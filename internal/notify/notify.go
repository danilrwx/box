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

// Package notify brings what programs on the machine have for the one sitting
// at this computer: a notification, a build that is done or a message that
// arrived, a web address to open in the browser, and a picture or a film to
// look at.
//
// Such a program runs notify-send or xdg-open, and a machine reached over ssh
// has nobody to show anything to. box puts scripts under those names on the
// machine (Server), and they hand each request to box over a connection of
// its own. What was said while no session was open is kept there and told as
// one when the next opens; an address is opened only while one is.
package notify

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

//go:embed shim.sh
var shim string

//go:embed open.sh
var opener string

//go:embed server.sh
var server string

// Server is the bash script that is the machine's end of the channel. It puts
// notify-send there for notifications and xdg-open for links, whichever the
// session is to have, and gives up when box has been silent for idle.
func Server(idle time.Duration, notifications, links bool) string {
	var names []string

	if notifications {
		names = append(names, "notify-send")
	}

	if links {
		names = append(names, "xdg-open")
	}

	return strings.NewReplacer(
		"@NOTIFY@", strings.TrimRight(shim, "\n"),
		"@OPEN@", strings.TrimRight(strings.Replace(opener, "@MEDIA@", strings.Join(media, "|"), 1), "\n"),
		"@NAMES@", strings.Join(names, " "),
		"@IDLE@", strconv.Itoa(int(idle.Seconds())),
		"@LIMIT@", strconv.Itoa(MaxFile),
	).Replace(server)
}

// MaxFile is the largest file the machine may send to be opened.
const MaxFile = 2 << 30

// media are the kinds of file this computer opens for the machine, by the end
// of the name: pictures, films, recordings and PDFs, which a viewer shows.
// Nothing that runs, and nothing a browser would run.
var media = []string{
	"jpg", "jpeg", "png", "gif", "webp", "heic", "bmp", "tiff",
	"mp4", "mov", "mkv", "webm", "avi", "m4v",
	"mp3", "ogg", "oga", "opus", "m4a", "wav", "flac",
	"pdf",
}

// MediaName makes the name a file of the machine is kept under here, or says
// that it is not one of the kinds this computer opens. Nothing of the path the
// machine gave survives but the last part, without what a name should not have.
func MediaName(name string) (string, bool) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:`, r) {
			return '_'
		}

		return r
	}, name)

	name = strings.TrimLeft(strings.TrimSpace(name), ".-")
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[len(runes)-120:])
	}

	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 {
		return "", false
	}

	kind := strings.ToLower(name[dot+1:])
	for _, known := range media {
		if kind == known {
			return name[:dot+1] + kind, true
		}
	}

	return "", false
}

// Home is this computer as the machine may use it. A nil function is something
// the session does not allow, or this computer cannot do.
type Home struct {
	// Show puts a notification on the screen.
	Show func(Notice)
	// Open opens a web address in the browser.
	Open func(address string)
	// File opens a picture, a film, a recording or a PDF that the machine
	// sent, with what this computer shows such things with. name is safe to
	// keep it under; content is all of it.
	File func(name string, content io.Reader)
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
	burst  = 5
	refill = 2 * time.Second
	// A browser tab is more than a line in a corner: three, and one more
	// every five seconds.
	linkBurst  = 3
	linkRefill = 5 * time.Second
	maxTitle   = 120
	maxBody    = 400
)

// Serve does what the machine asks of home until its end closes. in carries the
// machine's lines; out takes an empty line every beat, so that the machine
// knows box is there.
func Serve(in io.Reader, out io.Writer, home Home, beat time.Duration) error {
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

	notices := limiter{size: burst, every: refill, tokens: burst, last: time.Now()}
	links := limiter{size: linkBurst, every: linkRefill, tokens: linkBurst, last: time.Now()}

	lines := bufio.NewReader(in)

	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}

		line = strings.TrimSuffix(line, "\n")

		if header, ok := strings.CutPrefix(line, "file "); ok {
			allowed := false
			if home.File != nil {
				_, allowed = links.take(time.Now())
			}

			if err := receive(lines, header, home.File, allowed); err != nil {
				return err
			}

			continue
		}

		if address, ok := strings.CutPrefix(line, "open "); ok {
			if home.Open == nil || !webAddress(address) {
				continue
			}

			if _, allowed := links.take(time.Now()); allowed {
				home.Open(address)
			}

			continue
		}

		notice, ok := parse(line)
		if !ok || home.Show == nil {
			continue
		}

		if missed, allowed := notices.take(time.Now()); allowed {
			if missed > 0 {
				home.Show(Notice{Urgency: "normal", Title: plural(missed) + " more", Body: "They came faster than they can be shown."})
			}

			home.Show(notice)
		}
	}
}

// receive takes a file off the line: "SIZE NAME" was its header, and SIZE
// bytes follow. They are read to the last one whether or not the file is
// wanted, or what comes after would be read as lines. A header that makes no
// sense ends the channel: there is no telling where the next line begins.
func receive(in *bufio.Reader, header string, open func(string, io.Reader), allowed bool) error {
	digits, name, _ := strings.Cut(header, " ")

	size, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || size <= 0 || size > MaxFile {
		return fmt.Errorf("the machine sent a file of no sensible size: %q", digits)
	}

	content := io.LimitReader(in, size)

	if kept, ok := MediaName(name); ok && allowed && open != nil {
		open(kept, content)
	}

	_, err = io.Copy(io.Discard, content)

	return err
}

// webAddress says whether the machine may have this opened: an http or https
// address and nothing else. A file, or an address that starts a program of
// this computer, is not the machine's to open.
func webAddress(address string) bool {
	if len(address) > 2000 || strings.IndexFunc(address, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return false
	}

	parsed, err := url.Parse(address)

	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" && parsed.User == nil
}

// limiter lets size things through at once and one more every interval.
type limiter struct {
	size           int
	every          time.Duration
	tokens, missed int
	last           time.Time
}

// take says whether one may go through now, and how many were held back since
// the last one that did.
func (l *limiter) take(now time.Time) (missed int, allowed bool) {
	if earned := int(now.Sub(l.last) / l.every); earned > 0 {
		l.tokens = min(l.size, l.tokens+earned)
		l.last = l.last.Add(time.Duration(earned) * l.every)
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
