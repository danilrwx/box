#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Under the names xclip, wl-paste and wl-copy this stands for the clipboard of
# the computer you came from. Pasting asks it for the image on its clipboard, which
# is how Ctrl+V with a screenshot works in a program on this machine: only images
# travel that way, and only when asked for. Copying text sends it home through the
# terminal, so "something | xclip" and "something | wl-copy" work here.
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

# What is asked of us: mode is in (copy) or out (paste), type is what to paste or
# what is being copied. A copy takes its text from files (xclip), from the
# arguments (wl-copy) or, without either, from standard input.
mode=in type= files= text= given=0 trim=0 echo=0 words=0
parse() {
  case $self in wl-paste) mode=out ;; esac
  while [ $# -gt 0 ]; do
    case $words$self:$1 in
      1*) text=${text:+$text }$1; given=1 ;;
      0xclip:-o|0xclip:-out) mode=out ;;
      0xclip:-t|0xclip:-target) type=${2:-}; shift ;;
      0xclip:-selection|0xclip:-sel|0xclip:-display|0xclip:-d|0xclip:-l|0xclip:-loops) shift ;;
      0xclip:-r|0xclip:-rmlastnl) trim=1 ;;
      0xclip:-f|0xclip:-filter) echo=1 ;;
      0xclip:-*) ;;
      0xclip:*) files="$files$1
" ;;
      0wl-copy:-t|0wl-copy:--type) type=${2:-}; shift ;;
      0wl-copy:--type=*) type=${1#--type=} ;;
      0wl-copy:-s|0wl-copy:--seat) shift ;;
      0wl-copy:-n|0wl-copy:--trim-newline) trim=1 ;;
      0wl-copy:-c|0wl-copy:--clear) given=1 ;;
      0wl-copy:--) words=1 ;;
      0wl-copy:-*) ;;
      0wl-copy:*) text=${text:+$text }$1; given=1 ;;
      0wl-paste:-l|0wl-paste:--list-types) type=TARGETS ;;
      0wl-paste:-t|0wl-paste:--type) type=${2:-}; shift ;;
      0wl-paste:--type=*) type=${1#--type=} ;;
    esac
    [ $# -eq 0 ] || shift
  done
}
parse "$@"

# A program with a display of its own has a clipboard of its own, this
# machine's: someone is sitting at it, and box does not come between them.
seated() {
  [ -z "${DISPLAY:-}" ] || return 0
  case ${WAYLAND_DISPLAY:-} in
    ""|"$run/wayland"|"${run%/clip}"/codex.*/wayland) return 1 ;;
    *) return 0 ;;
  esac
}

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
  in:|in:text/*|in:TEXT|in:STRING|in:UTF8_STRING)
    # A copy of text: the terminal carries it home, as for any program here. It is
    # read whole first, so that one way failing leaves it for the next. The x keeps
    # the line feeds at its end, which a command substitution would drop.
    if [ "$given" = 1 ]; then
      data=${text}x
    elif [ -n "$files" ]; then
      data=$(printf '%s' "$files" | while IFS= read -r file; do cat -- "$file" || exit 1; done; echo x) || real "$@"
    else
      data=$(cat; echo x)
    fi
    data=${data%x}
    if [ "$trim" = 1 ]; then data=${data%
}; fi
    [ "$echo" = 0 ] || printf '%s' "$data"
    if [ -n "${TMUX:-}" ] && printf '%s' "$data" | tmux load-buffer -w - 2>/dev/null; then exit 0; fi
    { printf '\033]52;c;'; printf '%s' "$data" | base64 | tr -d '\n'; printf '\a'; } > /dev/tty 2>/dev/null || real "$@" ;;
  *)
    # Text from the clipboard of the computer you came from is never given.
    real "$@" ;;
esac
