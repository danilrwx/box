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

// Package clipboard puts text on this computer's clipboard with the program the
// system already has for it.
package clipboard

import (
	"bytes"
	"context"
	"os/exec"
)

// Command picks the program that reads the new clipboard from its standard
// input, or returns nil when this session has none.
func Command(goos string, getenv func(string) string, lookPath func(string) (string, error)) []string {
	var candidates [][]string

	switch {
	case goos == "darwin":
		candidates = [][]string{{"pbcopy"}}
	case getenv("WAYLAND_DISPLAY") != "":
		candidates = [][]string{{"wl-copy"}}
	case getenv("DISPLAY") != "":
		candidates = [][]string{{"xclip", "-selection", "clipboard", "-i"}, {"xsel", "--clipboard", "--input"}}
	}

	for _, argv := range candidates {
		if _, err := lookPath(argv[0]); err == nil {
			return argv
		}
	}

	return nil
}

// Write runs argv with text on its standard input.
func Write(ctx context.Context, argv []string, text []byte) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(text)

	return cmd.Run()
}
