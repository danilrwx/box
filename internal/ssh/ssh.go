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
	"strconv"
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
			"-o", "ControlPath="+filepath.Join(home, ".ssh", config.ControlName(m.Name, m.Agent)),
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
func Attach(m config.Machine, home, session string, clipboard, browser bool) []string {
	line := sessionCommand(m, session, clipboard, browser)
	if line != "" {
		line = terminalFallback + line
	}

	return command(m, home, true, line)
}

// Use a common terminal only when the machine can verify that the original is
// unavailable and the replacement exists. Keep the original in all other cases.
const terminalFallback = `if [ -n "${TERM:-}" ] && command -v infocmp >/dev/null 2>&1 && ! infocmp "$TERM" >/dev/null 2>&1 && infocmp xterm-256color >/dev/null 2>&1; then export TERM=xterm-256color; fi
`

// SessionCommand is the line the machine's shell runs to open the session: the
// multiplexer attaching to it or creating it, or a login shell. Empty when ssh's
// own login shell is all that is wanted.
func SessionCommand(m config.Machine, session string) string {
	return sessionCommand(m, session, false, false)
}

func sessionCommand(m config.Machine, session string, clipboard, browser bool) string {
	const login = `exec "${SHELL:-sh}" -l`

	name := shell.Quote(session)

	var line string

	tmux := "exec tmux new-session -A -s " + name
	if clipboard || browser {
		tmux = "box_tmux " + name
	}

	switch m.Multiplexer {
	case "tmux":
		line = tmux
	case "zellij":
		line = "exec zellij attach --create " + name
	case "herdr":
		line = "exec herdr"
	case config.Custom:
		line = strings.ReplaceAll(m.Attach, "{session}", name)
	case config.None:
		if m.Dir == "" && !clipboard && !browser {
			return ""
		}

		line = login
	default:
		// Not everyone has tmux, and nobody should need it to get in.
		line = "if command -v tmux >/dev/null 2>&1; then " + tmux + "; else " + login + "; fi"
	}

	if m.Dir != "" {
		// A directory that is not there is said so by the shell, and we go on.
		line = "cd " + shell.QuoteHome(m.Dir) + "; " + line
	}

	if clipboard || browser {
		line = desktopTmux + line
	}

	if clipboard {
		line = clipboardSession + line
	}

	if browser {
		line = browserSession + line
	}

	return line
}

// Set the session environment before the shell starts. A tmux server also keeps
// an environment for each session, which it uses when creating future panes.
const clipboardSession = `box_clipboard=
if [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}${WAYLAND_SOCKET:-}" ]; then
  box_socket=${XDG_RUNTIME_DIR:-/dev/shm}/box/clip/wayland
  if [ -S "$box_socket" ] || { [ "$(uname -s)" = Linux ] && command -v python3 >/dev/null 2>&1; }; then
    box_clipboard=$box_socket
    export WAYLAND_DISPLAY="$box_socket" XDG_SESSION_TYPE=wayland
  fi
fi
`

// Programs that explicitly select a browser can call the box opener in a
// headless session. Preserve the user's browser and real graphical displays.
const browserSession = `box_browser=
box_display=${WAYLAND_DISPLAY:-}
case "$box_display" in "${XDG_RUNTIME_DIR:-/dev/shm}/box/clip/wayland") box_display= ;; esac
if [ -z "${BROWSER+x}${DISPLAY:-}${WAYLAND_SOCKET:-}$box_display" ]; then
  box_browser=xdg-open
  export BROWSER="$box_browser"
fi
`

const desktopTmux = `box_tmux() {
  if [ -n "${box_browser:-}" ]; then
    case "$(tmux show-environment -g BROWSER 2>/dev/null)" in
      BROWSER=*|-BROWSER) box_browser= ;;
    esac
  fi
  if [ -z "${box_clipboard:-}${box_browser:-}" ]; then
    exec tmux new-session -A -s "$1"
  fi
  if tmux has-session -t "=$1" 2>/dev/null; then
    if [ -n "${box_clipboard:-}" ]; then
      case "$(tmux show-environment -t "=$1" WAYLAND_DISPLAY 2>/dev/null)" in
        WAYLAND_DISPLAY=?*) ;;
        *)
          case "$(tmux show-environment -t "=$1" DISPLAY 2>/dev/null)" in
            DISPLAY=?*) ;;
            *) tmux set-environment -t "=$1" WAYLAND_DISPLAY "$box_clipboard" \; set-environment -t "=$1" XDG_SESSION_TYPE wayland ;;
          esac ;;
      esac
    fi
    if [ -n "${box_browser:-}" ]; then
      case "$(tmux show-environment -t "=$1" BROWSER 2>/dev/null)" in
        BROWSER=*|-BROWSER) ;;
        *) tmux set-environment -t "=$1" BROWSER "$box_browser" ;;
      esac
    fi
  else
    if [ -n "${box_clipboard:-}" ]; then
      set -- "$@" -e "WAYLAND_DISPLAY=$box_clipboard" -e XDG_SESSION_TYPE=wayland
    fi
    if [ -n "${box_browser:-}" ]; then
      set -- "$@" -e "BROWSER=$box_browser"
    fi
  fi
  exec tmux new-session -A -s "$@"
}
`

// Write is the command line that replaces the file at rel, a path under the
// home on the machine, with what it reads on its standard input. The file is
// private to the user and appears whole or not at all.
func Write(m config.Machine, home, rel string) []string {
	file := shell.QuoteHome("~/" + rel)
	dir := shell.QuoteHome("~/" + filepath.Dir(rel))

	return command(m, home, false,
		"umask 077 && mkdir -p "+dir+" && cat > "+file+".box-new && mv "+file+".box-new "+file)
}

// Drop is the command line that puts a file dropped on the terminal into the
// folder at rel on the machine, under the name it has here or the first number
// that is free, and prints the path it was given there with the home written
// out. The content comes on its standard input; a file that is already there
// with the same content is answered with its own path.
func Drop(m config.Machine, home, rel, name string) []string {
	dir := shell.QuoteHome("~/" + rel)
	hold := shell.QuoteHome("~/.box/incoming")

	return command(m, home, false,
		"umask 077 && i="+hold+" && mkdir -p \"$i\" "+dir+
			" && t=\"$i/.drop-$$\" && cat > \"$t\" && n="+shell.Quote(name)+
			" && case \"$n\" in *.*) b=${n%.*}; e=.${n##*.};; *) b=$n; e=;; esac"+
			" && p="+dir+"/\"$n\" && k=1"+
			" && while [ -e \"$p\" ] && ! cmp -s \"$p\" \"$t\" 2>/dev/null; do p="+dir+"/\"$b-$k$e\"; k=$((k+1)); done"+
			" && mv -f \"$t\" \"$p\" && printf '%s\\n' \"$p\"")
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

// keeper holds what a session brought, secrets and the file of variables, on
// the machine for as long as someone feeds it lines. Each is in memory (the
// user's runtime directory, a tmpfs) behind a link at the path the programs
// expect. When the input ends, or stays silent for longer than the idle time,
// all of them are removed: a session that ended and a connection that died
// look the same from here. With no idle time (0) only the end of the input
// removes them.
//
// One keeper holds them all: every command to a machine is a session of the
// one connection, and a server gives a connection ten.
//
// A real file at a path is never replaced: that one is refused, by its number,
// and the rest are held. A link that a newer session has pointed elsewhere is
// left to it.
const keeper = `set -eu
umask 077
idle=%d
links=(%s)
sizes=(%s)
dir=${XDG_RUNTIME_DIR:-/dev/shm}/box
mkdir -p "$dir"
mems=()
cleanup() {
  i=0
  while [ "$i" -lt "${#mems[@]}" ]; do
    if [ -n "${mems[$i]}" ]; then
      rm -f "${mems[$i]}"
      [ "$(readlink "${links[$i]}" 2>/dev/null)" != "${mems[$i]}" ] || rm -f "${links[$i]}"
    fi
    i=$((i + 1))
  done
}
trap cleanup EXIT
i=0
while [ "$i" -lt "${#links[@]}" ]; do
  link=${links[$i]}
  # Byte by byte, with dd: the files come one after another down one pipe, and a
  # head that reads ahead, as the one of macOS does, takes the next file's
  # beginning with it. They are secrets, not archives; nothing is read for an
  # empty one.
  if [ -e "$link" ] && [ ! -L "$link" ]; then
    [ "${sizes[$i]}" -eq 0 ] || dd bs=1 count="${sizes[$i]}" > /dev/null 2>&1
    mems[$i]=
    echo "refused $i"
  else
    mkdir -p "$(dirname "$link")"
    mems[$i]=$(mktemp "$dir/XXXXXXXXXX")
    [ "${sizes[$i]}" -eq 0 ] || dd bs=1 count="${sizes[$i]}" > "${mems[$i]}" 2>/dev/null
    ln -sfn "${mems[$i]}" "$link"
  fi
  i=$((i + 1))
done
echo ready
if [ "$idle" -gt 0 ]; then
  while IFS= read -r -t "$idle" _; do :; done
else
  while IFS= read -r _; do :; done
fi
`

// Kept is one thing a keeper holds: where it is on the machine, under the
// home, and how many bytes it is.
type Kept struct {
	Rel  string
	Size int
}

// Keep is the command line that holds the session's files on the machine. It
// reads the content of each on its standard input, one after another, says
// "refused N" for one whose path is taken by a real file, answers "ready", and
// then expects a line more often than every idle seconds; with idle 0 it waits
// for the input to end, however long that takes.
func Keep(m config.Machine, home string, kept []Kept, idle time.Duration) []string {
	links := make([]string, len(kept))
	sizes := make([]string, len(kept))

	for i, item := range kept {
		links[i] = shell.QuoteHome("~/" + item.Rel)
		sizes[i] = strconv.Itoa(item.Size)
	}

	script := fmt.Sprintf(keeper, int(idle.Seconds()), strings.Join(links, " "), strings.Join(sizes, " "))

	return command(m, home, false, "exec bash -c "+shell.Quote(script))
}

// Forward is the command line that asks the shared connection to bring a port
// of the machine to this computer's localhost: here is the port on this
// computer, there the one on the machine. It asks the connection that is open
// and never makes one.
func Forward(m config.Machine, home string, here, there int) []string {
	return control(m, home, "forward", here, there)
}

// Unforward is the command line that takes such a port away again.
func Unforward(m config.Machine, home string, here, there int) []string {
	return control(m, home, "cancel", here, there)
}

func control(m config.Machine, home, what string, here, there int) []string {
	argv := append([]string{"ssh"}, Args(m, home)...)

	// "localhost" on both ends: whichever of the two families a program
	// listens on there, and a browser asks for here.
	return append(argv, "-O", what, "-L", fmt.Sprintf("localhost:%d:localhost:%d", here, there), m.Destination)
}

// Open is the command line that opens the shared connection to the machine
// and does nothing else. It is the one that may ask for a key or a password.
func Open(m config.Machine, home string) []string {
	return command(m, home, false, "true")
}

// Riding makes an ssh command line one that rides the connection already open
// to the machine, or does not run. Left to itself, an ssh that finds the
// shared connection full or gone quietly makes a new one, and a new one asks
// for the key: every command box sends beside a session would be a question on
// the screen. With nothing to authenticate with, such a command fails at once
// and without a word.
func Riding(argv []string) []string {
	if len(argv) == 0 || argv[0] != "ssh" {
		return argv
	}

	// The last of them is for the connection ssh would then make by itself:
	// it has nothing to connect through, so the machine is not even knocked at.
	only := []string{
		"-o", "ControlMaster=no", "-o", "BatchMode=yes", "-o", "ProxyCommand=/usr/bin/false",
		"-o", "IdentityAgent=none", "-o", "IdentitiesOnly=yes", "-o", "IdentityFile=/dev/null",
		"-o", "PubkeyAuthentication=no", "-o", "PasswordAuthentication=no", "-o", "KbdInteractiveAuthentication=no",
	}

	return append(append([]string{"ssh"}, only...), argv[1:]...)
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
