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
	"sync/atomic"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/paste"
)

type blank struct{}

func (blank) Image() []byte { return nil }

func TestTheImageChannelRecoversAfterASilentHelper(t *testing.T) {
	const idle = 160 * time.Millisecond

	starts := filepath.Join(t.TempDir(), "starts")

	// The first attempt fails. The second acknowledges startup, then goes
	// silent without closing. The third answers heartbeats.
	const helper = `
printf 'start\n' >> "$1"
case $(awk 'END { print NR }' "$1") in
  1) echo "not ready yet" >&2; exit 1 ;;
  2) echo ready; while IFS= read -r line; do :; done ;;
  *) echo ready; while IFS= read -r line; do echo pong; done ;;
esac
`

	var pongs atomic.Int32

	release, err := keepChannel([]string{"sh", "-c", helper, "helper", starts}, 15*time.Millisecond, idle, func(c *channel) {
		_ = paste.Serve(c.questions, c.stdin, blank{}, nil, func() {
			c.pong()
			pongs.Add(1)
		}, 15*time.Millisecond)
	})
	defer release()

	if err == nil || !strings.Contains(err.Error(), "not ready yet") {
		t.Fatalf("startup error = %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for pongs.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if pongs.Load() == 0 {
		t.Fatal("the channel did not recover")
	}

	time.Sleep(2 * idle)

	if log, _ := os.ReadFile(starts); strings.Count(string(log), "start") != 3 {
		t.Fatalf("healthy helper was replaced: %q", log)
	}

	release()
	time.Sleep(2 * idle)

	if log, _ := os.ReadFile(starts); strings.Count(string(log), "start") != 3 {
		t.Fatalf("helper was started after release: %q", log)
	}
}

// An end that cannot start at all is said so, once, when the session opens.
func TestAnImageChannelThatCannotStart(t *testing.T) {
	release, err := pasteChannel([]string{"sh", "-c", `echo "no bash here" >&2; exit 1`}, blank{}, nil)
	defer release()

	if err == nil || !strings.Contains(err.Error(), "no bash here") {
		t.Errorf("pasteChannel = %v", err)
	}
}
