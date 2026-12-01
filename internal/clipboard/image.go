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

package clipboard

import (
	"bytes"
	"context"
	"encoding/hex"
	"os/exec"
	"sync"
	"time"
)

// Images reads the image on this computer's clipboard with what the system has
// for it. It is nil when this session has no way to.
type Images struct {
	// list prints the types on the clipboard; get prints the PNG.
	list, get []string
	// decode turns what get printed into PNG bytes.
	decode func([]byte) []byte

	mu    sync.Mutex
	last  []byte
	asked time.Time
}

// NewImages picks the tools, as Command does for copying.
func NewImages(goos string, getenv func(string) string, lookPath func(string) (string, error)) *Images {
	var images *Images

	switch {
	case goos == "darwin":
		// macOS has no command for an image on the clipboard; AppleScript prints
		// it as «data PNGf89504E47…».
		images = &Images{
			get:    []string{"osascript", "-e", "try", "-e", "the clipboard as «class PNGf»", "-e", "end try"},
			decode: decodeAppleScript,
		}
	case getenv("WAYLAND_DISPLAY") != "":
		images = &Images{
			list: []string{"wl-paste", "--list-types"},
			get:  []string{"wl-paste", "--type", "image/png"},
		}
	case getenv("DISPLAY") != "":
		images = &Images{
			list: []string{"xclip", "-selection", "clipboard", "-o", "-t", "TARGETS"},
			get:  []string{"xclip", "-selection", "clipboard", "-o", "-t", "image/png"},
		}
	default:
		return nil
	}

	if _, err := lookPath(images.get[0]); err != nil {
		return nil
	}

	return images
}

// Image returns the PNG on the clipboard, or nothing. A program asks twice in
// a row, for the types and then for the image: the second answer is the first.
func (i *Images) Image() []byte {
	i.mu.Lock()
	defer i.mu.Unlock()

	if time.Since(i.asked) < 2*time.Second {
		return i.last
	}

	i.last, i.asked = i.read(), time.Now()

	return i.last
}

func (i *Images) read() []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if i.list != nil {
		types, err := exec.CommandContext(ctx, i.list[0], i.list[1:]...).Output()
		if err != nil || !bytes.Contains(types, []byte("image/png")) {
			return nil
		}
	}

	out, err := exec.CommandContext(ctx, i.get[0], i.get[1:]...).Output()
	if err != nil {
		return nil
	}

	if i.decode != nil {
		return i.decode(out)
	}

	return out
}

// decodeAppleScript reads «data PNGf89504E47…».
func decodeAppleScript(out []byte) []byte {
	_, digits, found := bytes.Cut(out, []byte("PNGf"))
	if !found {
		return nil
	}

	digits, _, _ = bytes.Cut(digits, []byte("»"))

	image := make([]byte, hex.DecodedLen(len(digits)))
	if _, err := hex.Decode(image, bytes.TrimSpace(digits)); err != nil {
		return nil
	}

	return image
}
