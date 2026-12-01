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
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestProxyPutsThePasswordFirst(t *testing.T) {
	var out bytes.Buffer

	code, err := proxy(
		[]string{"sh", "-c", `IFS= read -r line; printf '[%s]' "$line"; cat`},
		"s3cret pass", strings.NewReader("SSH-2.0-then the connection"), &out, io.Discard,
	)
	if err != nil || code != 0 {
		t.Fatalf("proxy = %d, %v", code, err)
	}

	if want := "[s3cret pass]SSH-2.0-then the connection"; out.String() != want {
		t.Errorf("the command read %q, want %q", out.String(), want)
	}
}

// ssh keeps its end of the pipe open for as long as it waits; when sudo says
// no, we must not wait with it.
func TestProxyEndsWithTheCommand(t *testing.T) {
	forever, hold := io.Pipe()
	defer hold.Close() //nolint:errcheck // a test

	done := make(chan int, 1)

	go func() {
		code, _ := proxy([]string{"sh", "-c", "exit 3"}, "wrong", forever, io.Discard, io.Discard)
		done <- code
	}()

	select {
	case code := <-done:
		if code != 3 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("proxy is still waiting for input after the command has gone")
	}
}

func TestProxyNeedsACommand(t *testing.T) {
	if _, err := proxy(nil, "", strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Error("no error")
	}
}
