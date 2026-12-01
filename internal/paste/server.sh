# The machine's end of the image channel, run by box over ssh for as long as a
# session is open. It keeps a pair of pipes: a shim writes a question into one
# and reads the answer from the other, and we carry both to box and back.
# Standard output takes questions to box; standard input brings "SIZE\n" and
# that many bytes back, and an empty line now and then to say box is alive.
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
dir=$(mktemp -d "$run/clip.XXXXXXXXXX")

# The latest session answers; when it goes, the name goes unless someone newer took it.
cleanup() {
  [ "$(readlink "$run/clip" 2>/dev/null)" != "$dir" ] || rm -f "$run/clip"
  rm -rf "$dir"
}
trap cleanup EXIT

mkfifo "$dir/req" "$dir/resp"
echo $$ > "$dir/pid"
ln -sfn "$dir" "$run/clip"

# The shims: one script under two names, in the one directory a login shell
# has on its PATH ahead of the system's. A file of the user's own with such a
# name is left alone.
cat > "$dir/shim" <<'BOX_SHIM'
@SHIM@
BOX_SHIM
for name in xclip wl-paste; do
  if [ -e "$bin/$name" ] && ! grep -q '^# Put here by box\.' "$bin/$name" 2>/dev/null; then continue; fi
  cp "$dir/shim" "$bin/.$name.new" && chmod 755 "$bin/.$name.new" && mv "$bin/.$name.new" "$bin/$name"
done

# Read-write: the pipe then has a reader whether or not a shim is writing.
exec 3<>"$dir/req"
echo ready

idle=@IDLE@
last=$SECONDS
while :; do
  if IFS= read -r -t 2 question <&3; then
    printf '%s\n' "$question"
    size=
    while IFS= read -r size; do [ -z "$size" ] || break; done
    [ -n "$size" ] || exit 0
    # All of it off the connection first, so a shim that gave up cannot leave
    # half an image in the way of the next answer.
    head -c "$size" > "$dir/body"
    # Nobody takes it: whoever asked was killed, and its lock would shut out
    # everyone after it.
    timeout 5 sh -c 'cat "$1" > "$2"' sh "$dir/body" "$dir/resp" || rmdir "$dir/lock" 2>/dev/null || true
    last=$SECONDS
    continue
  fi

  # Nothing was asked. Is box still there?
  while :; do
    status=0
    IFS= read -r -t 0.05 _ || status=$?
    [ "$status" = 0 ] || break
    last=$SECONDS
  done
  [ "$status" -gt 128 ] || exit 0
  [ $((SECONDS - last)) -lt "$idle" ] || exit 0
done
