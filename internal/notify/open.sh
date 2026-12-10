#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Under the name xdg-open this opens things on the computer you came from, for
# a program that runs here without a display: a web address in the browser
# there (a link in a chat, the page a command-line tool wants you to sign in
# on), and a picture, a film, a recording or a PDF in what that computer shows
# them with. Only while a session of box is open. Everything else goes to the
# real xdg-open, if there is one, and so does everything asked by a program
# that has a display on this machine.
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

# The box clipboard provides no graphical session.
wayland=${WAYLAND_DISPLAY:-}
case "$wayland" in "$run/clip/wayland"|"$run"/codex.*/wayland) wayland= ;; esac
if [ -n "${DISPLAY:-}$wayland" ] || [ $# -ne 1 ] || ! alive; then real "$@"; fi

# One line, short enough to go down a pipe in one piece.
case $1 in
  *[[:cntrl:]]*) real "$@" ;;
esac
[ "${#1}" -le 2000 ] || real "$@"

case $1 in
  http://*|https://*)
    [ -f "$run/notify/links" ] || real "$@"
    case $1 in *[[:space:]]*) real "$@" ;; esac
    printf 'open %s\n' "$1" > "$run/notify/req"
    exit 0 ;;
esac

# A picture, a film, a recording, a PDF: the file itself goes home and is opened
# there. box takes nothing else, so nothing else is offered.
[ -f "$run/notify/files" ] || real "$@"
file=${1#file://}
[ -f "$file" ] && [ -r "$file" ] || real "$@"
case $(printf '%s' "${file##*.}" | tr '[:upper:]' '[:lower:]') in
  @MEDIA@) ;;
  *) real "$@" ;;
esac
dir=$(cd "$(dirname "$file")" 2>/dev/null && pwd -P) || real "$@"
printf 'file %s\n' "$dir/${file##*/}" > "$run/notify/req"
