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

// Package shell writes words for a POSIX shell to read back unchanged.
package shell

import "strings"

// Quote makes s one word.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteHome makes s one word, with a leading ~ still meaning the home of
// whoever runs the shell.
func QuoteHome(s string) string {
	if s == "~" {
		return `"$HOME"`
	}

	if rest, ok := strings.CutPrefix(s, "~/"); ok {
		return `"$HOME"/` + Quote(rest)
	}

	return Quote(s)
}

// Join makes one command line of the words.
func Join(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = QuoteHome(word)
	}

	return strings.Join(quoted, " ")
}
