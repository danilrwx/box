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

package clipboard_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/danilrwx/box/internal/clipboard"
)

func TestCommand(t *testing.T) {
	tests := []struct {
		name      string
		goos      string
		env       map[string]string
		installed []string
		want      []string
	}{
		{"macOS", "darwin", nil, []string{"pbcopy"}, []string{"pbcopy"}},
		{"Wayland", "linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-copy", "xclip"}, []string{"wl-copy"}},
		{"X11", "openbsd", map[string]string{"DISPLAY": ":0"}, []string{"xclip", "xsel"}, []string{"xclip", "-selection", "clipboard", "-i"}},
		{"X11 with xsel only", "linux", map[string]string{"DISPLAY": ":0"}, []string{"xsel"}, []string{"xsel", "--clipboard", "--input"}},
		{"a console", "linux", nil, []string{"xclip", "wl-copy"}, nil},
		{"Wayland without the tool", "linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(key string) string { return tt.env[key] }
			lookPath := func(name string) (string, error) {
				if slices.Contains(tt.installed, name) {
					return "/usr/bin/" + name, nil
				}

				return "", errors.New("not found")
			}

			if got := clipboard.Command(tt.goos, getenv, lookPath); !slices.Equal(got, tt.want) {
				t.Errorf("Command = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "clipboard")

	err := clipboard.Write(context.Background(), []string{"sh", "-c", `cat > "$0"`, file}, []byte("привет"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "привет" {
		t.Errorf("the clipboard got %q", got)
	}
}

func TestNewImages(t *testing.T) {
	installed := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }
	env := func(vars map[string]string) func(string) string {
		return func(key string) string { return vars[key] }
	}

	if clipboard.NewImages("darwin", env(nil), installed) == nil {
		t.Error("macOS has osascript")
	}

	if clipboard.NewImages("linux", env(map[string]string{"WAYLAND_DISPLAY": "wayland-0"}), installed) == nil {
		t.Error("Wayland with wl-paste")
	}

	for name, images := range map[string]*clipboard.Images{
		"a console":          clipboard.NewImages("linux", env(nil), installed),
		"X11 without xclip":  clipboard.NewImages("linux", env(map[string]string{"DISPLAY": ":0"}), missing),
		"macOS, somehow not": clipboard.NewImages("darwin", env(nil), missing),
	} {
		if images != nil {
			t.Errorf("%s has no way to read an image", name)
		}
	}
}

// The tools are stood in for by scripts of the same names on the PATH.
func TestImage(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00pixels")
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")

	script := func(name, body string) {
		t.Helper()

		text := "#!/bin/sh\necho \"" + name + " $*\" >> \"" + calls + "\"\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o755); err != nil { //nolint:gosec // a script must be executable
			t.Fatal(err)
		}
	}

	file := filepath.Join(bin, "image")
	if err := os.WriteFile(file, png, 0o600); err != nil {
		t.Fatal(err)
	}

	script("wl-paste", `case "$*" in --list-types) echo text/plain; echo image/png ;; *) cat "`+file+`" ;; esac`)
	script("osascript", `printf '\302\253data PNGf%s\302\273\n' "$(od -An -tx1 "`+file+`" | tr -d ' \n' | tr a-f A-F)"`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	wayland := clipboard.NewImages("linux", func(string) string { return "wayland-0" }, exec.LookPath)
	if got := wayland.Image(); !bytes.Equal(got, png) {
		t.Errorf("Wayland: %q", got)
	}

	// Asked again at once, the tools are not run a second time.
	before, _ := os.ReadFile(calls)

	wayland.Image()

	if after, _ := os.ReadFile(calls); !bytes.Equal(before, after) {
		t.Errorf("the tools ran again: %s", after)
	}

	mac := clipboard.NewImages("darwin", func(string) string { return "" }, exec.LookPath)
	if got := mac.Image(); !bytes.Equal(got, png) {
		t.Errorf("macOS: %q", got)
	}

	// Only text on the clipboard: nothing, and the image is not even asked for.
	script("wl-paste", `case "$*" in --list-types) echo text/plain ;; *) echo "a password" ;; esac`)

	text := clipboard.NewImages("linux", func(string) string { return "wayland-0" }, exec.LookPath)
	if got := text.Image(); got != nil {
		t.Errorf("text came out as an image: %q", got)
	}
}
