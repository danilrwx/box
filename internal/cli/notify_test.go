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
	"errors"
	"reflect"
	"testing"

	"github.com/danilrwx/box/internal/notify"
)

// Whatever the machine says, it is shown as the target's, and it stays words:
// on macOS they are arguments of the script, never part of it.
func TestANotificationIsShownAsTheTargets(t *testing.T) {
	found := func(string) (string, error) { return "/usr/bin/notify-send", nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }

	notice := notify.Notice{Urgency: "critical", App: "Loop TUI", Title: `Anna" & display dialog "x`, Body: "5 &lt; 7 &amp; more"}

	mac := notification("darwin", missing, "vm", notice)

	want := []string{"osascript", "-e", appleScript, "vm · Loop TUI", `Anna" & display dialog "x`, "5 < 7 & more"}
	if !reflect.DeepEqual(mac, want) {
		t.Errorf("macOS: %q", mac)
	}

	linux := notification("linux", found, "vm", notify.Notice{Urgency: "low", Title: "-done", Body: "all of it"})

	want = []string{"notify-send", "--app-name=box", "--urgency=low", "--", "vm: -done", "all of it"}
	if !reflect.DeepEqual(linux, want) {
		t.Errorf("Linux: %q", linux)
	}

	if shower("linux", missing) != nil || shower("openbsd", missing) != nil {
		t.Error("a computer without notify-send was given something to show with")
	}

	if shower("darwin", missing) == nil || shower("linux", found) == nil {
		t.Error("a computer that can show was given nothing to show with")
	}
}

func TestAPageIsOpenedWithThisComputersOwnOpener(t *testing.T) {
	found := func(string) (string, error) { return "/usr/bin/it", nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }

	if got := opening("darwin", found, "https://example.org/?a=1&b=2"); !reflect.DeepEqual(got, []string{"open", "https://example.org/?a=1&b=2"}) {
		t.Errorf("macOS: %q", got)
	}

	if got := opening("linux", found, "https://example.org/"); !reflect.DeepEqual(got, []string{"xdg-open", "https://example.org/"}) {
		t.Errorf("Linux: %q", got)
	}

	if browser("linux", missing) != nil || browser("linux", found) == nil {
		t.Error("whether there is something to open with was not told apart")
	}
}
