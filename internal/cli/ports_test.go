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
	"reflect"
	"testing"
)

// The ports of the machine an address leads to: its own, and those it says to
// come back to.
func TestAnAddressSaysWhichPortsOfTheMachineItNeeds(t *testing.T) {
	for address, want := range map[string][]int{
		"http://localhost:3000/":             {3000},
		"http://127.0.0.1:8080/path?x=1":     {8080},
		"http://[::1]:9000/":                 {9000},
		"https://example.org/":               nil,
		"https://example.org:8443/":          nil,
		"http://localhost/":                  nil,
		"http://localhost:80/":               nil,
		"http://localhost.example.org:3000/": nil,
		"file:///etc/passwd":                 nil,
		"https://gitlab.example.org/oauth/authorize?client_id=x&redirect_uri=http%3A%2F%2Flocalhost%3A7171%2Fauth%2Fredirect&state=y": {7171},
		"http://localhost:3000/?next=http%3A%2F%2F127.0.0.1%3A3001%2F&again=http%3A%2F%2Flocalhost%3A3000%2F":                         {3000, 3001},
		"https://example.org/?to=localhost:5000": nil,
	} {
		if got := loopbackPorts(address); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", address, got, want)
		}
	}
}
