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

// Package env brings environment variables to programs on the machine.
//
// A variable cannot be taken back: it is copied into every process that
// inherits it and stays there until the process ends. So box does not put them
// into the session's environment. They are a file in the machine's memory for
// as long as the session lasts (the same keeper as for secrets). A shell with
// box-env's hook loads them before a prompt and drops them when the file is
// gone; a program started through box-env gets them alone.
package env

import (
	_ "embed"
	"strings"
)

// File is where the variables are on the machine, relative to the home: a link
// to the file in memory, there while a session is open.
const File = ".local/state/box/env"

// Wrapper is where box-env is put on the machine, relative to the home.
const Wrapper = ".local/bin/box-env"

// Script is box-env itself.
//
//go:embed box-env.sh
var Script string

// Var is one variable.
type Var struct {
	Name, Value string
}

// Render writes the variables as a file for a POSIX shell to read: one
// "export NAME='value'" for each. A value may hold anything, quotes and line
// feeds included.
//
// The first line is for a shell that follows the file: session, which differs
// from one session to the next, so that the shell sees a new file without
// reading it all, and the names, which it will have to unset one day.
func Render(session string, vars []Var) []byte {
	var file strings.Builder

	file.WriteString("# box: " + session + " ")

	for i, v := range vars {
		if i > 0 {
			file.WriteString(" ")
		}

		file.WriteString(v.Name)
	}

	file.WriteString("\n")

	for _, v := range vars {
		file.WriteString("export " + v.Name + "='" + strings.ReplaceAll(v.Value, "'", `'\''`) + "'\n")
	}

	return []byte(file.String())
}
