#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Under the name notify-send this shows a notification on the computer you came
# from, for a program that runs here without a display: a build that is done, a
# message that arrived. While no session of box is open it goes to the real
# notify-send, if there is one that works, and is otherwise kept, to be told as
# one when you are back. A program that has a display on this machine always
# gets the real notify-send.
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
    "$dir/$self" "$@"
    return
  done
  IFS=$old
  return 127
}

# The box clipboard provides no graphical session.
wayland=${WAYLAND_DISPLAY:-}
case "$wayland" in "$run/clip/wayland"|"$run"/codex.*/wayland) wayland= ;; esac
if [ -n "${DISPLAY:-}$wayland" ]; then
  real "$@"
  exit
fi

# A session of box is open and its end here is alive.
alive() { [ -p "$run/notify/req" ] && kill -0 "$(cat "$run/notify/pid" 2>/dev/null)" 2>/dev/null; }

# Nobody is there. This machine may be able to say it itself.
if ! alive && real "$@" 2>/dev/null; then exit 0; fi

urgency=normal app= title= body= words=0 seen=0
while [ $# -gt 0 ]; do
  case $words:$1 in
    0:-u|0:--urgency) urgency=${2:-normal}; [ $# -lt 2 ] || shift ;;
    0:--urgency=*) urgency=${1#--urgency=} ;;
    0:-a|0:--app-name) app=${2:-}; [ $# -lt 2 ] || shift ;;
    0:--app-name=*) app=${1#--app-name=} ;;
    0:-t|0:--expire-time|0:-i|0:--icon|0:-c|0:--category|0:-h|0:--hint|0:-r|0:--replace-id|0:-A|0:--action|0:-e)
      [ $# -lt 2 ] || shift ;;
    0:--) words=1 ;;
    0:-*) ;;
    *)
      seen=$((seen + 1))
      case $seen in 1) title=$1 ;; 2) body=$1 ;; esac ;;
  esac
  shift
done
case $urgency in low|normal|critical) ;; *) urgency=normal ;; esac

# One line: the fields have no tabs or line ends of their own, and the whole is
# short enough to go down a pipe in one piece.
flat() { printf '%s' "$1" | tr '\t\n\r' '   ' | cut -c "1-$2"; }
line=$(printf '%s\t%s\t%s\t%s' "$urgency" "$(flat "$app" 60)" "$(flat "$title" 200)" "$(flat "$body" 600)")

if alive; then
  printf 'say %s\n' "$line" > "$run/notify/req"
  exit 0
fi

# Kept in memory, the last hundred, for the next session to tell.
umask 077
mkdir -p "$run" || exit 0
kept=$run/notify.kept
printf '%s\n' "$line" >> "$kept"
if [ "$(wc -l < "$kept")" -gt 100 ]; then
  tail -n 100 "$kept" > "$kept.new" && mv "$kept.new" "$kept"
fi
exit 0
