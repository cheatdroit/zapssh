#!/bin/sh
# Installs zapssh for the current user on Linux, without root.
#   ZAPSSH_VERSION=v0.1.0   install that version instead of the latest
#   ZAPSSH_DIR=/some/dir    install there instead of ~/.local/bin
set -eu

fail() { echo "zapssh installer: $*" >&2; exit 1; }

fetch() { # url file
  if command -v curl >/dev/null; then curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null; then wget -q "$1" -O "$2"
  else fail "curl or wget is needed"; fi || fail "could not download $1"
}

main() {
  [ "$(uname -s)" = Linux ] || fail "only Linux is supported here; on Windows use install.ps1"
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "there is no build for $(uname -m)" ;;
  esac
  url=https://github.com/@REPO@/releases/latest/download
  [ -z "${ZAPSSH_VERSION:-}" ] || url=https://github.com/@REPO@/releases/download/$ZAPSSH_VERSION
  url=${ZAPSSH_DOWNLOAD:-$url} # for testing
  dir=${ZAPSSH_DIR:-$HOME/.local/bin}
  file=zapssh_linux_$arch.tar.gz

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  fetch "$url/$file" "$tmp/$file"
  fetch "$url/checksums.txt" "$tmp/checksums.txt"
  want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
  got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$got" ] || fail "the download is damaged: its checksum does not match. Nothing was installed."

  tar -xzf "$tmp/$file" -C "$tmp" zapssh
  mkdir -p "$dir"
  # Replacing by rename works even while zapssh is running.
  cp "$tmp/zapssh" "$dir/.zapssh.new"
  chmod 755 "$dir/.zapssh.new"
  mv -f "$dir/.zapssh.new" "$dir/zapssh"

  echo "Installed $("$dir/zapssh" --version) in $dir"
  command -v ssh >/dev/null || echo "zapssh also needs OpenSSH. Install the package openssh-client (Debian, Ubuntu) or openssh-clients (Fedora, RHEL)."
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "To run it by name, add this line to your ~/.profile and log in again:"
       echo "  export PATH=\"$dir:\$PATH\"" ;;
  esac
}

main # last, so that a half-downloaded script does nothing
