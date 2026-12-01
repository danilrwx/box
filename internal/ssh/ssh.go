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
	"fmt"
	"path/filepath"
	"strings"
	"time"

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

// keeper holds one secret on the machine for as long as someone feeds it lines.
// The content lives in memory (the user's runtime directory, a tmpfs) behind a
// link at the path the programs expect. When the input ends, or stays silent
// for longer than the idle time, both are removed: a session that ended and a
// connection that died look the same from here.
//
// A real file at the path is never replaced, and a link that a newer session
// has pointed elsewhere is left to it.
const keeper = `set -eu
umask 077
link=%s size=%d idle=%d
if [ -e "$link" ] && [ ! -L "$link" ]; then
  echo "there is a file at $link already; box will not replace it" >&2
  exit 1
fi
dir=${XDG_RUNTIME_DIR:-/dev/shm}/box
mkdir -p "$dir" "$(dirname "$link")"
mem=$(mktemp "$dir/XXXXXXXXXX")
trap 'rm -f "$mem"; [ "$(readlink "$link" 2>/dev/null)" != "$mem" ] || rm -f "$link"' EXIT
head -c "$size" > "$mem"
ln -sfn "$mem" "$link"
echo ready
while IFS= read -r -t "$idle" _; do :; done
`

// Keep is the argument list that holds a secret at rel on the machine. ssh
// reads size bytes of content on its standard input, answers "ready", and then
// expects a line more often than every idle seconds.
func Keep(m config.Machine, home, rel string, size int, idle time.Duration) []string {
	script := fmt.Sprintf(keeper, shell.QuoteHome("~/"+rel), size, int(idle.Seconds()))

	return append(Args(m, home), m.Destination, "exec bash -c "+shell.Quote(script))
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
