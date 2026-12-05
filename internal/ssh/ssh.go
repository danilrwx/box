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
		// One connection per target, kept for a while after the last session: the
		// key is asked for once, not on every command. Per target and not per
		// address: two targets may name the same machine and reach it two ways.
		args = append(args,
			"-o", "ControlMaster=auto",
			"-o", "ControlPath="+filepath.Join(home, ".ssh", config.ControlName(m.Name)),
			"-o", "ControlPersist=10m",
		)
	}

	for _, arg := range m.SSHArgs {
		args = append(args, expandHome(arg, home))
	}

	return args
}

// command is the full command line, ssh first, that runs a line of shell on
// the machine. An empty line asks for the user's login shell.
func command(m config.Machine, home string, terminal bool, line string) []string {
	argv := append([]string{"ssh"}, Args(m, home)...)
	if terminal {
		argv = append(argv, "-t")
	}

	argv = append(argv, m.Destination)
	if line != "" {
		argv = append(argv, line)
	}

	return argv
}

// Attach is the command line for an interactive session called session; the
// name is empty where the machine's sessions have none.
func Attach(m config.Machine, home, session string) []string {
	return command(m, home, true, SessionCommand(m, session))
}

// SessionCommand is the line the machine's shell runs to open the session: the
// multiplexer attaching to it or creating it, or a login shell. Empty when ssh's
// own login shell is all that is wanted.
func SessionCommand(m config.Machine, session string) string {
	const login = `exec "${SHELL:-sh}" -l`

	name := shell.Quote(session)

	var line string

	switch m.Multiplexer {
	case "tmux":
		line = "exec tmux new-session -A -s " + name
	case "zellij":
		line = "exec zellij attach --create " + name
	case "herdr":
		line = "exec herdr"
	case config.Custom:
		line = strings.ReplaceAll(m.Attach, "{session}", name)
	case config.None:
		if m.Dir == "" {
			return ""
		}

		line = login
	default:
		// Not everyone has tmux, and nobody should need it to get in.
		line = "if command -v tmux >/dev/null 2>&1; then exec tmux new-session -A -s " + name + "; else " + login + "; fi"
	}

	if m.Dir != "" {
		// A directory that is not there is said so by the shell, and we go on.
		line = "cd " + shell.QuoteHome(m.Dir) + "; " + line
	}

	return line
}

// Write is the command line that replaces the file at rel, a path under the
// home on the machine, with what it reads on its standard input. The file is
// private to the user and appears whole or not at all.
func Write(m config.Machine, home, rel string) []string {
	file := shell.QuoteHome("~/" + rel)
	dir := shell.QuoteHome("~/" + filepath.Dir(rel))

	return command(m, home, false,
		"umask 077 && mkdir -p "+dir+" && cat > "+file+".box-new && mv "+file+".box-new "+file)
}

// Install is the command line that puts a program of box's own at rel on the
// machine, from its standard input. The first lines of such a program say
// whose it is; a file there that does not say so is someone else's and stays.
func Install(m config.Machine, home, rel string) []string {
	file := shell.QuoteHome("~/" + rel)
	dir := shell.QuoteHome("~/" + filepath.Dir(rel))

	return command(m, home, false,
		"if [ -e "+file+" ] && ! grep -q '^# Put here by box\\.' "+file+" 2>/dev/null; then cat > /dev/null; "+
			"echo "+shell.Quote("there is a file at ~/"+rel+" already; box will not replace it")+" >&2; exit 1; fi; "+
			"mkdir -p "+dir+" && cat > "+file+".box-new && chmod 755 "+file+".box-new && mv "+file+".box-new "+file)
}

// ShareList is the command line that lists the regular files of the folder at
// rel on the machine, a line each: path, size and time of writing, parted by
// tabs. The folder is made if it is not there.
func ShareList(m config.Machine, home, rel string) []string {
	dir := shell.QuoteHome("~/" + rel)

	return command(m, home, false,
		"umask 077 && mkdir -p "+dir+" && cd "+dir+" && find . -type f -printf '%P\\t%s\\t%T@\\n'")
}

// ShareRead is the command line that prints the file at rel on the machine.
func ShareRead(m config.Machine, home, rel string) []string {
	return command(m, home, false, "cat -- "+shell.QuoteHome("~/"+rel))
}

// ShareRemove is the command line that removes the file at rel on the machine,
// and the folders it leaves empty, up to but not including the folder root.
func ShareRemove(m config.Machine, home, root, rel string) []string {
	file := shell.QuoteHome("~/" + root + "/" + rel)
	top := shell.QuoteHome("~/" + root)

	return command(m, home, false,
		"f="+file+"; top="+top+"; rm -f -- \"$f\"; d=${f%/*}; "+
			"while [ \"$d\" != \"$top\" ] && rmdir -- \"$d\" 2>/dev/null; do d=${d%/*}; done; :")
}

// keeper holds one secret on the machine for as long as someone feeds it lines.
// The content lives in memory (the user's runtime directory, a tmpfs) behind a
// link at the path the programs expect. When the input ends, or stays silent
// for longer than the idle time, both are removed: a session that ended and a
// connection that died look the same from here. With no idle time (0) only the
// end of the input removes them.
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
if [ "$idle" -gt 0 ]; then
  while IFS= read -r -t "$idle" _; do :; done
else
  while IFS= read -r _; do :; done
fi
`

// Keep is the command line that holds a secret at rel on the machine. It
// reads size bytes of content on its standard input, answers "ready", and then
// expects a line more often than every idle seconds; with idle 0 it waits for
// the input to end, however long that takes.
func Keep(m config.Machine, home, rel string, size int, idle time.Duration) []string {
	script := fmt.Sprintf(keeper, shell.QuoteHome("~/"+rel), size, int(idle.Seconds()))

	return command(m, home, false, "exec bash -c "+shell.Quote(script))
}

// Check asks whether the shared connection to the machine is already open: ssh
// exits with 0 if it is.
func Check(m config.Machine, home string) []string {
	return append(append([]string{"ssh"}, Args(m, home)...), "-O", "check", m.Destination)
}

// SudoFree asks the machine whether sudo there works without a password: ssh
// exits with 0 if it does.
func SudoFree(m config.Machine, home string) []string {
	return append(append([]string{"ssh"}, Args(m, home)...), "-a", m.Destination, "sudo -n true")
}

// Paste is the command line for the machine's end of the image channel: it
// runs script, which is paste.Server.
func Paste(m config.Machine, home, script string) []string {
	return command(m, home, false, "exec bash -c "+shell.Quote(script))
}

// Notify is the command line for the machine's end of the notification
// channel: it runs script, which is notify.Server.
func Notify(m config.Machine, home, script string) []string {
	return command(m, home, false, "exec bash -c "+shell.Quote(script))
}

func expandHome(arg, home string) string {
	if rest, ok := strings.CutPrefix(arg, "~/"); ok {
		return filepath.Join(home, rest)
	}

	return arg
}
