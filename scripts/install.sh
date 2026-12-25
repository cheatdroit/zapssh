#!/bin/sh
# Installs velosh for the current user on Linux, without root.
#   VELOSH_VERSION=v0.1.0   install that version instead of the latest
#   VELOSH_DIR=/some/dir    install there instead of ~/.local/bin
set -eu

fail() { echo "velosh installer: $*" >&2; exit 1; }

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
  [ -z "${VELOSH_VERSION:-}" ] || url=https://github.com/@REPO@/releases/download/$VELOSH_VERSION
  url=${VELOSH_DOWNLOAD:-$url} # for testing
  dir=${VELOSH_DIR:-$HOME/.local/bin}
  file=velosh_linux_$arch.tar.gz

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  fetch "$url/$file" "$tmp/$file"
  fetch "$url/checksums.txt" "$tmp/checksums.txt"
  want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
  got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
  [ -n "$want" ] && [ "$want" = "$got" ] || fail "the download is damaged: its checksum does not match. Nothing was installed."

  tar -xzf "$tmp/$file" -C "$tmp" velosh
  mkdir -p "$dir"
  # Replacing by rename works even while velosh is running.
  cp "$tmp/velosh" "$dir/.velosh.new"
  chmod 755 "$dir/.velosh.new"
  mv -f "$dir/.velosh.new" "$dir/velosh"

  echo "Installed $("$dir/velosh" --version) in $dir"
  command -v ssh >/dev/null || echo "velosh also needs OpenSSH. Install the package openssh-client (Debian, Ubuntu) or openssh-clients (Fedora, RHEL)."
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "To run it by name, add this line to your ~/.profile and log in again:"
       echo "  export PATH=\"$dir:\$PATH\"" ;;
  esac
}

main # last, so that a half-downloaded script does nothing
