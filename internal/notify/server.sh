# The machine's end of the notification channel, run by box over ssh for as
# long as a session is open. The notify-send that box puts here writes one line
# per notification into a pipe, and we carry it to box. Standard output takes
# the lines to box; standard input brings an empty line now and then to say box
# is alive.
set -eu
umask 077

# The loop below waits for fractions of a second and tells a timeout from the
# end of input; bash 3, which macOS still ships, can do neither.
if [ "${BASH_VERSINFO[0]}" -lt 4 ]; then
  echo "the machine's bash is too old for this (version 4 or newer is needed)" >&2
  exit 1
fi

run=${XDG_RUNTIME_DIR:-/dev/shm}/box
bin=$HOME/.local/bin
mkdir -p "$run" "$bin"
dir=$(mktemp -d "$run/notify.XXXXXXXXXX")

# The latest session answers; when it goes, the name goes unless someone newer took it.
cleanup() {
  [ "$(readlink "$run/notify" 2>/dev/null)" != "$dir" ] || rm -f "$run/notify"
  rm -rf "$dir"
}
trap cleanup EXIT

mkfifo "$dir/req"
echo $$ > "$dir/pid"

# The shim, in the one directory a login shell has on its PATH ahead of the
# system's. A file of the user's own with that name is left alone.
cat > "$dir/shim" <<'BOX_SHIM'
@SHIM@
BOX_SHIM
if [ ! -e "$bin/notify-send" ] || grep -q '^# Put here by box\.' "$bin/notify-send" 2>/dev/null; then
  cp "$dir/shim" "$bin/.notify-send.new" && chmod 755 "$bin/.notify-send.new" && mv "$bin/.notify-send.new" "$bin/notify-send"
fi

# Read-write: the pipe then has a reader whether or not a shim is writing.
exec 3<>"$dir/req"
echo ready

# What was said while nobody was here, kept by the shim: how many, and the last
# few, as one line. Taken away first, so that it is told once.
kept=$run/notify.kept
if [ -s "$kept" ] && mv "$kept" "$dir/kept" 2>/dev/null; then
  count=$(wc -l < "$dir/kept" | tr -d ' ')
  printf 'kept %s' "$count"
  tail -n 3 "$dir/kept" | awk -F '\t' '{ printf "\t%s", ($2 == "" ? "" : $2 ": ") $3 }'
  printf '\n'
  rm -f "$dir/kept"
fi

# From here on the shims may write.
ln -sfn "$dir" "$run/notify"

# How long box has been silent is counted in turns of this loop, about two
# seconds each, and not read off the clock: a laptop that slept wakes with the
# clock hours ahead, and nobody was silent for those hours.
idle=@IDLE@
quiet=0
while :; do
  if IFS= read -r -t 2 said <&3; then
    printf 'say %s\n' "$said"
    continue
  fi

  # Nothing was said. Is box still there?
  quiet=$((quiet + 2))
  while :; do
    status=0
    IFS= read -r -t 0.05 _ || status=$?
    [ "$status" = 0 ] || break
    quiet=0
  done
  [ "$status" -gt 128 ] || exit 0
  [ "$quiet" -lt "$idle" ] || exit 0
done
