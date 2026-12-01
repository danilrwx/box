#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Under the names xclip and wl-paste this asks the computer you
# came from for the image on its clipboard, which is how Ctrl+V with a screenshot
# works in a program on this machine. Only images travel, and only when asked for.
# Everything else goes to the real program of the same name, if there is one,
# and so does everything asked by a program that has a display on this machine.
run=${XDG_RUNTIME_DIR:-/dev/shm}/box/clip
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
  exit 1
}

# A session of box is open and its end here is alive.
alive() { [ -p "$run/req" ] && kill -0 "$(cat "$run/pid" 2>/dev/null)" 2>/dev/null; }

# ask REQUEST FILE: the question goes down the pipe with our process number, and
# the answer appears as a file of that number. No two askers share anything, so
# one that is killed in the middle holds nobody up.
ask() {
  echo "$$ $1" > "$run/req"
  tries=0
  until [ -e "$run/reply.$$" ]; do
    tries=$((tries + 1))
    [ "$tries" -lt 600 ] || return 1
    sleep 0.05
  done
  cat "$run/reply.$$" > "$2"
  rm -f "$run/reply.$$"
}

# What is asked of us: mode is in (copy) or out (paste), type is what to paste.
mode=in type=
parse() {
  case $self in wl-paste) mode=out ;; esac
  while [ $# -gt 0 ]; do
    case $self:$1 in
      xclip:-o|xclip:-out) mode=out ;;
      xclip:-t|xclip:-target) type=${2:-}; shift ;;
      xclip:-selection|xclip:-sel|xclip:-display|xclip:-d|xclip:-l|xclip:-loops) shift ;;
      wl-paste:-l|wl-paste:--list-types) type=TARGETS ;;
      wl-paste:-t|wl-paste:--type) type=${2:-}; shift ;;
      wl-paste:--type=*) type=${1#--type=} ;;
    esac
    [ $# -eq 0 ] || shift
  done
}
parse "$@"

# A program with a display of its own has a clipboard of its own, this
# machine's: someone is sitting at it, and box does not come between them.
seated() { [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; }

if seated || ! alive; then real "$@"; fi

# Nothing for the asker from afar: the real program has the last word.
pass() {
  rm -f "$answer"
  real "$@"
}

case $mode:$type in
  out:TARGETS)
    answer=$(mktemp "$run/answer.XXXXXXXXXX") || exit 1
    trap 'rm -f "$answer"' EXIT
    ask types "$answer" && [ -s "$answer" ] || pass "$@"
    cat "$answer" ;;
  out:image/*)
    answer=$(mktemp "$run/answer.XXXXXXXXXX") || exit 1
    trap 'rm -f "$answer"' EXIT
    ask "get $type" "$answer" && [ -s "$answer" ] || pass "$@"
    cat "$answer" ;;
  in:*)
    # A copy: the terminal carries it home, as for any program here.
    if [ -n "${TMUX:-}" ] && tmux load-buffer -w - 2>/dev/null; then exit 0; fi
    { printf '\033]52;c;'; base64 | tr -d '\n'; printf '\a'; } > /dev/tty 2>/dev/null || real "$@" ;;
  *)
    # Text from the clipboard of the computer you came from is never given.
    real "$@" ;;
esac
