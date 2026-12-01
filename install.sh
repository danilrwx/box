#!/bin/sh
# Install box from its latest release:
#
#   curl -fsSL https://raw.githubusercontent.com/danilrwx/box/master/install.sh | sh
#
# BOX_VERSION=v0.1.0   a release other than the latest
# BOX_INSTALL_DIR=DIR  where the binary goes (default ~/.local/bin)
# BOX_BASE_URL=URL     a mirror: the directory that holds the archives
#
# The archive is checked against the release's sha256sums.txt before anything is
# installed.
set -eu

repo=https://github.com/danilrwx/box

say() { printf '%s\n' "$*"; }
fail() { printf 'install: %s\n' "$*" >&2; exit 1; }

# asset OS MACHINE: the release archive for a system, as uname names it.
asset() {
  case $1 in
    Linux) asset_os=linux ;;
    Darwin) asset_os=darwin ;;
    OpenBSD) asset_os=openbsd ;;
    *) return 1 ;;
  esac
  case $2 in
    x86_64|amd64) asset_arch=amd64 ;;
    aarch64|arm64) asset_arch=arm64 ;;
    *) return 1 ;;
  esac
  printf 'box_%s_%s.tar.gz\n' "$asset_os" "$asset_arch"
}

# checksum FILE: its SHA-256 with whatever this system has for it.
checksum() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    sha256 -q "$1"
  fi
}

# fetch URL FILE
fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 -o "$2" "$1"
  elif command -v ftp >/dev/null 2>&1; then
    ftp -V -o "$2" "$1"
  else
    wget -q -O "$2" "$1"
  fi
}

self_test() {
  [ "$(asset Linux x86_64)" = box_linux_amd64.tar.gz ] || fail 'self-test: Linux x86_64'
  [ "$(asset Linux aarch64)" = box_linux_arm64.tar.gz ] || fail 'self-test: Linux aarch64'
  [ "$(asset Darwin arm64)" = box_darwin_arm64.tar.gz ] || fail 'self-test: Darwin arm64'
  [ "$(asset OpenBSD amd64)" = box_openbsd_amd64.tar.gz ] || fail 'self-test: OpenBSD amd64'
  if asset Plan9 amd64 >/dev/null; then fail 'self-test: Plan9 has no build'; fi
  if asset Linux riscv64 >/dev/null; then fail 'self-test: riscv64 has no build'; fi

  self_tmp=$(mktemp)
  printf 'box' > "$self_tmp"
  self_sum=$(checksum "$self_tmp")
  rm -f "$self_tmp"
  [ "$self_sum" = 26f8567f2569182294c3fa5b9f9cb2270b554eef628b4c149cf82a42888ff4ae ] || fail "self-test: sha256 of \"box\" is $self_sum"
  say 'install.sh: ok'
}

if [ "${1:-}" = --self-test ]; then
  self_test
  exit 0
fi

name=$(asset "$(uname -s)" "$(uname -m)") ||
  fail "no build for $(uname -s) $(uname -m); build from source: go install github.com/danilrwx/box/cmd/box@latest"

if [ -n "${BOX_BASE_URL:-}" ]; then
  base=$BOX_BASE_URL
elif [ -n "${BOX_VERSION:-}" ]; then
  base=$repo/releases/download/$BOX_VERSION
else
  base=$repo/releases/latest/download
fi
dir=${BOX_INSTALL_DIR:-$HOME/.local/bin}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

say "Downloading $name"
fetch "$base/$name" "$tmp/$name" || fail "could not download $base/$name"
fetch "$base/sha256sums.txt" "$tmp/sha256sums.txt" || fail 'could not download sha256sums.txt'

want=$(awk -v name="$name" '$2 == name || $2 == "*" name {print $1}' "$tmp/sha256sums.txt")
[ -n "$want" ] || fail "sha256sums.txt has no line for $name"
got=$(checksum "$tmp/$name")
[ "$got" = "$want" ] || fail "checksum mismatch for $name: got $got, want $want"

tar -xzf "$tmp/$name" -C "$tmp" box
mkdir -p "$dir"
install -m 0755 "$tmp/box" "$dir/box"

say "Installed $("$dir/box" version) to $dir/box"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) say "Add $dir to your PATH to run it as \"box\"." ;;
esac
say 'Try: box HOST   (any host from ~/.ssh/config)'
