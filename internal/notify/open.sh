#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Under the name xdg-open this opens a web address in the browser of the
# computer you came from, for a program that runs here without a display: a
# link in a chat, the page a command-line tool wants you to sign in on. Only
# http and https addresses travel, and only while a session of box is open.
# Everything else goes to the real xdg-open, if there is one, and so does
# everything asked by a program that has a display on this machine.
run=${XDG_RUNTIME_DIR:-/dev/shm}/box
self=${0##*/}

# The real program of our name: the first on the PATH that is not a copy of
# this script. Two copies in two directories would otherwise call each other
# for ever.
real() {
  old=$IFS; IFS=:
  for dir in $PATH; do
    IFS=$old
    [ -x "$dir/$self" ] || continue
    if grep -q '^# Put here by box\.' "$dir/$self" 2>/dev/null; then continue; fi
    exec "$dir/$self" "$@"
  done
  IFS=$old
  # What xdg-open itself says when it has nothing to open with.
  exit 3
}

# A session of box is open and its end here is alive.
alive() { [ -p "$run/notify/req" ] && kill -0 "$(cat "$run/notify/pid" 2>/dev/null)" 2>/dev/null; }

# A program with a display of its own has a browser of its own, this machine's.
if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] || [ $# -ne 1 ] || ! alive; then real "$@"; fi

case $1 in
  http://*|https://*) ;;
  *) real "$@" ;;
esac
# One line, short enough to go down a pipe in one piece.
case $1 in
  *[[:space:][:cntrl:]]*) real "$@" ;;
esac
[ "${#1}" -le 2000 ] || real "$@"

printf 'open %s\n' "$1" > "$run/notify/req"
