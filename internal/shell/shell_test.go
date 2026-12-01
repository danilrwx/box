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

package shell_test

import (
	"os/exec"
	"testing"

	"github.com/danilrwx/box/internal/shell"
)

// The shell must see exactly the words we meant.
func TestQuoteSurvivesAShell(t *testing.T) {
	for _, word := range []string{"plain", "two words", "it's", `a"b$HOME;rm -rf /`, "", "ёж\tтаб", "~user", "a~/b"} {
		for name, quote := range map[string]func(string) string{"Quote": shell.Quote, "QuoteHome": shell.QuoteHome} {
			out, err := exec.Command("sh", "-c", "printf %s "+quote(word)).Output()
			if err != nil {
				t.Fatal(err)
			}

			if string(out) != word {
				t.Errorf("%s(%q) reached the shell as %q", name, word, out)
			}
		}
	}
}

func TestJoinKeepsTheHome(t *testing.T) {
	cmd := exec.Command("sh", "-c", `for word in `+shell.Join([]string{"-F", "~/my lima/ssh.config", "~", "a b"})+`; do printf '[%s]' "$word"; done`)
	cmd.Env = []string{"HOME=/home/d"}

	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	if want := "[-F][/home/d/my lima/ssh.config][/home/d][a b]"; string(out) != want {
		t.Errorf("the shell saw %s, want %s", out, want)
	}
}
