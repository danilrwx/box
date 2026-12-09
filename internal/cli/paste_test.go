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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type blank struct{}

func (blank) Image() []byte { return nil }

// A laptop sleeps, a machine restarts: the machine's end of the image channel
// goes while the session stays. box starts it again, and stops when told to.
func TestTheImageChannelIsStartedAgain(t *testing.T) {
	pasteRetry = 20 * time.Millisecond

	starts := filepath.Join(t.TempDir(), "starts")
	count := func() int {
		log, _ := os.ReadFile(starts)

		return strings.Count(string(log), "\n")
	}

	// An end that comes up, says it is ready, and is gone at once.
	release, err := pasteChannel([]string{"sh", "-c", `echo start >> "$0"; echo ready`, starts}, blank{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for range 200 {
		if count() >= 3 {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	if count() < 3 {
		t.Fatalf("started %d times; it should keep coming back", count())
	}

	release()

	after := count()

	time.Sleep(150 * time.Millisecond)

	if count() != after {
		t.Errorf("started again after the session ended: %d, then %d", after, count())
	}
}

// An end that cannot start at all is said so, once, when the session opens.
func TestAnImageChannelThatCannotStart(t *testing.T) {
	_, err := pasteChannel([]string{"sh", "-c", `echo "no bash here" >&2; exit 1`}, blank{}, nil)
	if err == nil || !strings.Contains(err.Error(), "no bash here") {
		t.Errorf("pasteChannel = %v", err)
	}
}
