# The machine's end of the image channel, run by box over ssh for as long as a
# session is open. A shim writes "ID QUESTION" into a pipe and waits for a file
# called reply.ID; we carry the question to box and the answer back.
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

mkfifo "$dir/req"
echo $$ > "$dir/pid"
ln -sfn "$dir" "$run/clip"

# The shims: one script under three names, in the one directory a login shell
# has on its PATH ahead of the system's. A file of the user's own with such a
# name is left alone.
cat > "$dir/shim" <<'BOX_SHIM'
@SHIM@
BOX_SHIM
for name in xclip wl-paste wl-copy; do
  if [ -e "$bin/$name" ] && ! grep -q '^# Put here by box\.' "$bin/$name" 2>/dev/null; then continue; fi
  cp "$dir/shim" "$bin/.$name.new" && chmod 755 "$bin/.$name.new" && mv "$bin/.$name.new" "$bin/$name"
done

# Read-write: the pipe then has a reader whether or not a shim is writing.
exec 3<>"$dir/req"
echo ready

# How long box has been silent is counted in turns of this loop, about two
# seconds each, and not read off the clock: a laptop that slept wakes with the
# clock hours ahead, and nobody was silent for those hours.
idle=@IDLE@
quiet=0
while :; do
  if IFS= read -r -t 2 asked <&3; then
    id=${asked%% *}
    case $id in ''|*[!0-9]*) continue ;; esac
    printf '%s\n' "${asked#* }"
    size=
    while IFS= read -r size; do [ -z "$size" ] || break; done
    [ -n "$size" ] || exit 0
    # Whole or not at all: the shim takes the file the moment it has its name.
    head -c "$size" > "$dir/reply.$id.new"
    mv "$dir/reply.$id.new" "$dir/reply.$id"
    quiet=0
    continue
  fi

  # Nothing was asked. Is box still there?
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
