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

// Package ssh builds the command lines for the system ssh. box does not speak
// the protocol itself: the user's ~/.ssh/config, jump hosts, agent and its
// confirmation dialog then work exactly as they do without box.
package ssh

import (
	"path/filepath"
	"strings"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/shell"
)

// Args are the arguments every ssh to the machine starts with, up to and not
// including the destination.
func Args(m config.Machine, home string) []string {
	args := make([]string, 0, len(m.SSHArgs)+6)

	if m.Multiplex {
		// One connection per machine, kept for a while after the last session: the
		// key is asked for once, not on every command.
		args = append(args,
			"-o", "ControlMaster=auto",
			"-o", "ControlPath="+filepath.Join(home, ".ssh", "box-%C"),
			"-o", "ControlPersist=10m",
		)
	}

	for _, arg := range m.SSHArgs {
		args = append(args, expandHome(arg, home))
	}

	return args
}

// Attach is the full argument list for an interactive session: the tmux session
// called session, or a login shell when it is empty.
func Attach(m config.Machine, home, session string) []string {
	args := append(Args(m, home), "-t", m.Destination)

	if session == "" {
		return args
	}

	return append(args, TmuxCommand(session, m.Dir))
}

// Write is the argument list that replaces the file at rel, a path under the
// home on the machine, with what ssh reads on its standard input. The file is
// private to the user and appears whole or not at all.
func Write(m config.Machine, home, rel string) []string {
	file := shell.QuoteHome("~/" + rel)
	dir := shell.QuoteHome("~/" + filepath.Dir(rel))

	command := "umask 077 && mkdir -p " + dir + " && cat > " + file + ".box-new && mv " + file + ".box-new " + file

	return append(Args(m, home), m.Destination, command)
}

// TmuxCommand attaches to the session, creating it in dir first if it is not
// there. It is a line for the remote shell.
func TmuxCommand(session, dir string) string {
	command := "exec tmux new-session -A -s " + shell.Quote(session)
	if dir != "" {
		command += " -c " + shell.QuoteHome(dir)
	}

	return command
}

func expandHome(arg, home string) string {
	if rest, ok := strings.CutPrefix(arg, "~/"); ok {
		return filepath.Join(home, rest)
	}

	return arg
}
