# The machine's end of the image channel, run by box over ssh for as long as a
# session is open. A shim writes "ID QUESTION" into a pipe and waits for a file
# called reply.ID; we carry the question to box and the answer back. A copy
# request carries a file named copy.ID from the Wayland reader back to box.
# Standard output takes questions to box; standard input brings "SIZE\n" and
# that many bytes back. A blank heartbeat gets a pong on standard output.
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
  if [ -n "${tmux_pid:-}" ]; then
    kill "$tmux_pid" 2>/dev/null || true
    wait "$tmux_pid" 2>/dev/null || true
  fi
  if [ -n "${wayland_pid:-}" ]; then
    kill "$wayland_pid" 2>/dev/null || true
    wait "$wayland_pid" 2>/dev/null || true
  fi
  [ "$(readlink "$run/clip" 2>/dev/null)" != "$dir" ] || rm -f "$run/clip"
  rm -rf "$dir"
}
trap cleanup EXIT

mkfifo "$dir/req"
echo $$ > "$dir/pid"

# The clipboard tools go in the one directory a login shell
# has on its PATH ahead of the system's. A file of the user's own with such a
# name is left alone.
cat > "$dir/wl-paste" <<'BOX_SHIM'
@SHIM@
BOX_SHIM
chmod 700 "$dir/wl-paste"
if [ "$(uname -s)" = Linux ] && command -v python3 >/dev/null 2>&1; then
  cat > "$dir/wayland.py" <<'BOX_WAYLAND'
@WAYLAND@
BOX_WAYLAND
  (
    unset DISPLAY WAYLAND_DISPLAY WAYLAND_SOCKET
    cd "$dir"
    exec python3 wayland.py "$dir/wl-paste" "$$"
  ) </dev/null >/dev/null &
  wayland_pid=$!
  for ((try=0; try<50; try++)); do
    [ ! -S "$dir/wayland" ] || break
    kill -0 "$wayland_pid" 2>/dev/null || break
    sleep 0.02
  done
fi

for name in xclip wl-paste wl-copy; do
  if [ -e "$bin/$name" ] && ! grep -q '^# Put here by box\.' "$bin/$name" 2>/dev/null; then continue; fi
  temp=$(mktemp "$bin/.$name.XXXXXXXXXX")
  if ! cp "$dir/wl-paste" "$temp" || ! chmod 755 "$temp" || ! mv "$temp" "$bin/$name"; then
    rm -f "$temp"
    exit 1
  fi
done

# Read-write: the pipe then has a reader whether or not a shim is writing.
exec 3<>"$dir/req"
ln -sfn "$dir" "$run/clip"
tmux_session=@TMUX_SESSION@
if [ -n "$tmux_session" ] && [ -z "${DISPLAY:-}${WAYLAND_DISPLAY:-}${WAYLAND_SOCKET:-}" ] &&
   command -v tmux >/dev/null 2>&1 && command -v python3 >/dev/null 2>&1; then
  cat > "$dir/tmux.py" <<'BOX_TMUX'
@TMUX_BRIDGE@
BOX_TMUX
  python3 "$dir/tmux.py" "$tmux_session" 3>&- </dev/null >/dev/null &
  tmux_pid=$!
fi
echo ready

idle=@IDLE@
last_ping=$SECONDS
wayland_ready=false
[ ! -S "$dir/wayland" ] || wayland_ready=true

pong() {
  printf 'pong\n'
  last_ping=$SECONDS
}

while :; do
  while :; do
    status=0
    IFS= read -r -t 0.05 ping || status=$?
    [ "$status" -gt 128 ] && break
    [ "$status" = 0 ] || exit 0
    [ -z "$ping" ] || exit 1
    pong
  done
  # SECONDS rounds to whole seconds. A heartbeat just before the tick must
  # still get the full idle interval.
  [ "$((SECONDS - last_ping))" -le "$idle" ] || exit 0
  if "$wayland_ready"; then
    kill -0 "$wayland_pid" 2>/dev/null && [ -S "$dir/wayland" ] || exit 1
  fi

  # Check stdin for heartbeats even if no shim sends a request.
  if IFS= read -r -t 0.2 asked <&3; then
    id=${asked%% *}
    question=${asked#* }
    if [ "$question" = copy ]; then
      case $id in ''|*[!a-zA-Z0-9_]*) continue ;; esac
      path="$dir/copy.$id"
      if [ -f "$path" ]; then
        size=$(wc -c < "$path")
        printf 'copy %d\n' "$size"
        cat "$path"
        rm -f "$path"
      fi
      continue
    fi
    case $id in ''|*[!0-9]*) continue ;; esac
    printf '%s\n' "$question"
    while :; do
      IFS= read -r -t "$idle" size || exit 0
      [ -z "$size" ] || break
      pong
    done
    case $size in *[!0-9]*) exit 1 ;; esac
    # The shim takes the file as soon as it has its name. TCP can close during
    # the transfer, and head treats a short read at EOF as success.
    head -c "$size" > "$dir/reply.$id.new"
    [ "$(wc -c < "$dir/reply.$id.new")" -eq "$size" ] || exit 0
    mv "$dir/reply.$id.new" "$dir/reply.$id"
  fi
done
