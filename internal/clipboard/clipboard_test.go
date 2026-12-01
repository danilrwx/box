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
	"context"
	"errors"
	"os"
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
