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
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/danilrwx/box/internal/notify"
)

// notifyChannel starts the machine's end of the channel home and does what it
// asks. The returned function ends it for good.
func notifyChannel(argv []string, home notify.Home) (func(), error) {
	return keepChannel(argv, channelRetry, channelIdle, time.Now, func(c *channel) {
		_ = notify.Serve(c.questions, c.stdin, home, c.pong, channelBeat)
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

// desktopOpener opens web addresses and local files with the system opener.
func desktopOpener(goos string, lookPath func(string) (string, error)) func(string) error {
	return func(target string) error {
		argv := opening(goos, lookPath, target)
		if argv == nil {
			return errors.New("system opener unavailable")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		return exec.CommandContext(ctx, argv[0], argv[1:]...).Run()
	}
}

// browser opens web addresses on this computer, or is nil where it cannot.
func browser(goos string, lookPath func(string) (string, error)) func(string) {
	if opening(goos, lookPath, "") == nil {
		return nil
	}

	open := desktopOpener(goos, lookPath)

	return func(address string) { _ = open(address) }
}

// opened is how long a file the machine sent is kept here: long enough to look
// at it, and gone the day after.
const opened = 24 * time.Hour

// mediaReceiver saves incoming files and tells the user where to find them.
func mediaReceiver(cacheDir func() (string, error), stderr io.Writer) func(string, io.Reader) string {
	cache, err := cacheDir()
	if err != nil {
		return nil
	}

	dir := filepath.Join(cache, "box", "opened")

	return func(name string, content io.Reader) string {
		path, err := keepFile(dir, name, content, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "box: could not save %q: %v\r\n", name, err)
			return ""
		}

		fmt.Fprintf(stderr, "box: saved %q\r\n", path)

		return path
	}
}

const (
	maxMediaCache = 128 << 20
	maxMediaFiles = 128
)

// keepFile writes content as name in a directory of its own under dir, and
// removes what was kept there more than a day ago.
func keepFile(dir, name string, content io.Reader, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close() //nolint:errcheck // closing releases the cache lock

	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", fmt.Errorf("the file cache is busy: %w", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}

	var (
		used  int64
		count int
	)

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			return "", err
		}

		path := filepath.Join(dir, entry.Name())
		if now.Sub(info.ModTime()) > opened {
			if err := os.RemoveAll(path); err != nil {
				return "", err
			}

			continue
		}

		files, err := os.ReadDir(path)
		if err != nil {
			return "", err
		}

		for _, file := range files {
			info, err := file.Info()
			if err != nil {
				return "", err
			}

			used += info.Size()
			count++
		}
	}

	remaining := min(int64(notify.MaxFile), maxMediaCache-used)
	if remaining <= 0 || count >= maxMediaFiles {
		return "", errors.New("the file cache is full")
	}

	own, err := os.MkdirTemp(dir, "*")
	if err != nil {
		return "", err
	}

	path := filepath.Join(own, filepath.Base(name))

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = os.Remove(own)
		return "", err
	}

	size, copyErr := io.Copy(file, io.LimitReader(content, remaining))
	if copyErr == nil && size == remaining {
		extra, err := io.CopyN(io.Discard, content, 1)
		if extra != 0 {
			copyErr = errors.New("the file exceeds the remaining cache quota")
		} else if !errors.Is(err, io.EOF) {
			copyErr = err
		}
	}

	if err := errors.Join(copyErr, file.Close()); err != nil {
		_ = os.RemoveAll(own)
		return "", err
	}

	return path, nil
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
		return []string{"osascript", "-e", appleScript, from, notice.Title, notice.Body}
	default:
		if _, err := lookPath("notify-send"); err != nil {
			return nil
		}

		return []string{"notify-send", "--app-name=box", "--urgency=" + notice.Urgency, "--", from + ": " + html.EscapeString(notice.Title), html.EscapeString(notice.Body)}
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
