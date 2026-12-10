# The machine's end of the channel home, run by box over ssh for as long as a
# session is open. The notify-send and the xdg-open that box puts here write a
# line into a pipe, a notification or an address to open, and we carry it to
# box. Standard output takes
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
if @LINKS@; then touch "$dir/links"; fi
if @FILES@; then touch "$dir/files"; fi

# The shims, in the one directory a login shell has on its PATH ahead of the
# system's: those this session is to have. A file of the user's own with such a
# name is left alone.
cat > "$dir/notify-send" <<'BOX_SHIM'
@NOTIFY@
BOX_SHIM
cat > "$dir/xdg-open" <<'BOX_SHIM'
@OPEN@
BOX_SHIM
for name in @NAMES@; do
  if [ -e "$bin/$name" ] && ! grep -q '^# Put here by box\.' "$bin/$name" 2>/dev/null; then continue; fi
  cp "$dir/$name" "$bin/.$name.new" && chmod 755 "$bin/.$name.new" && mv "$bin/.$name.new" "$bin/$name"
done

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

# send FILE: its size and name on a line, then exactly that many bytes, whatever
# becomes of the file meanwhile: box counts them.
send() {
  [ -f "$1" ] && [ -r "$1" ] || return 0
  size=$(wc -c < "$1" | tr -d ' ')
  [ "$size" -gt 0 ] && [ "$size" -le @LIMIT@ ] || return 0
  printf 'file %s %s\n' "$size" "${1##*/}"
  { cat -- "$1"; head -c "$size" /dev/zero; } 2>/dev/null | head -c "$size"
}

# How long box has been silent is counted in turns of this loop, about two
# seconds each, and not read off the clock: a laptop that slept wakes with the
# clock hours ahead, and nobody was silent for those hours.
idle=@IDLE@
quiet=0
while :; do
  if IFS= read -r -t 2 said <&3; then
    case $said in
      'file '*) send "${said#file }" ;;
      *) printf '%s\n' "$said" ;;
    esac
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
