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

package cli

import (
	"context"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/danilrwx/box/internal/notify"
)

// notifyChannel starts the machine's end of the channel home and does what it
// asks. The returned function ends it for good.
func notifyChannel(argv []string, home notify.Home) (func(), error) {
	return keepChannel(argv, func(c *channel) {
		_ = notify.Serve(c.questions, c.stdin, home, secretIdle/3)
	})
}

// opening is the command line of this computer that opens a web address in
// the browser, or a file in its viewer; nil where there is nothing to open
// with.
func opening(goos string, lookPath func(string) (string, error), what string) []string {
	name := "xdg-open"
	if goos == "darwin" {
		name = "open"
	}

	if _, err := lookPath(name); err != nil {
		return nil
	}

	return []string{name, what}
}

// browser opens web addresses on this computer, or is nil where it cannot.
func browser(goos string, lookPath func(string) (string, error)) func(string) {
	if opening(goos, lookPath, "") == nil {
		return nil
	}

	return func(address string) {
		argv := opening(goos, lookPath, address)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_ = exec.CommandContext(ctx, argv[0], argv[1:]...).Run()
	}
}

// opened is how long a file the machine sent is kept here: long enough to look
// at it, and gone the day after.
const opened = 24 * time.Hour

// viewer keeps a media file the machine sent, private to the user and under a
// name the machine did not choose the place of, and opens it with what this
// computer shows such files with. It is nil where there is nothing to open
// with, or nowhere to keep it.
func viewer(goos string, lookPath func(string) (string, error), cacheDir func() (string, error)) func(string, io.Reader) {
	cache, err := cacheDir()
	if err != nil || opening(goos, lookPath, "") == nil {
		return nil
	}

	dir := filepath.Join(cache, "box", "opened")

	return func(name string, content io.Reader) {
		path, err := keepFile(dir, name, content, time.Now())
		if err != nil {
			return
		}

		argv := opening(goos, lookPath, path)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_ = exec.CommandContext(ctx, argv[0], argv[1:]...).Run()
	}
}

// keepFile writes content as name in a directory of its own under dir, and
// removes what was kept there more than a day ago.
func keepFile(dir, name string, content io.Reader, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	if old, err := os.ReadDir(dir); err == nil {
		for _, entry := range old {
			if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > opened {
				_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
			}
		}
	}

	own, err := os.MkdirTemp(dir, "*")
	if err != nil {
		return "", err
	}

	path := filepath.Join(own, filepath.Base(name))

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}

	if _, err := io.Copy(file, content); err != nil {
		_ = file.Close()
		_ = os.RemoveAll(own)

		return "", err
	}

	return path, file.Close()
}

// macOS shows what a script asks it to. The text comes as arguments and never
// as part of the script: the machine does not get to write AppleScript.
const appleScript = `on run argv
display notification (item 3 of argv) with title (item 1 of argv) subtitle (item 2 of argv)
end run`

// notification is the command line of this computer that shows notice as the
// target's; nil where there is nothing to show it with. Every one carries the
// target's name first, so that nothing a machine says can pass for this
// computer's own.
func notification(goos string, lookPath func(string) (string, error), target string, notice notify.Notice) []string {
	from := target
	if notice.App != "" {
		from += " · " + notice.App
	}

	switch goos {
	case "darwin":
		// notify-send takes markup in the body, and its callers escape for it.
		return []string{"osascript", "-e", appleScript, from, notice.Title, html.UnescapeString(notice.Body)}
	default:
		if _, err := lookPath("notify-send"); err != nil {
			return nil
		}

		return []string{"notify-send", "--app-name=box", "--urgency=" + notice.Urgency, "--", from + ": " + notice.Title, notice.Body}
	}
}

// shower shows notifications on this computer, or is nil where it cannot.
func shower(goos string, lookPath func(string) (string, error)) func(string, notify.Notice) {
	if notification(goos, lookPath, "", notify.Notice{}) == nil {
		return nil
	}

	return func(target string, notice notify.Notice) {
		argv := notification(goos, lookPath, target, notice)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = exec.CommandContext(ctx, argv[0], argv[1:]...).Run()
	}
}
