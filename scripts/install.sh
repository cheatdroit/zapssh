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

put() { # program
  # Replacing by rename works even while the program is running.
  cp "$tmp/$1" "$dir/.$1.new"
  chmod 755 "$dir/.$1.new"
  mv -f "$dir/.$1.new" "$dir/$1"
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

  tar -xzf "$tmp/$file" -C "$tmp"
  mkdir -p "$dir"
  put zapssh
  echo "Installed $("$dir/zapssh" --version) in $dir"
  if [ -f "$tmp/zapssh-desktop" ] && [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
    put zapssh-desktop
    data=${XDG_DATA_HOME:-$HOME/.local/share}
    mkdir -p "$data/applications" "$data/icons/hicolor/256x256/apps"
    cp "$tmp/zapssh.png" "$data/icons/hicolor/256x256/apps/"
    sed "s|^Exec=.*|Exec=\"$dir/zapssh-desktop\"|" "$tmp/zapssh.desktop" > "$data/applications/zapssh.desktop"
    echo "The app is in your applications menu: zapssh"
    PATH="$PATH:/sbin:/usr/sbin" ldconfig -p 2>/dev/null | grep -q libwebkitgtk-6.0.so.4 ||
      echo "It also needs WebKitGTK 6.0. Install the package libwebkitgtk-6.0-4 (Debian, Ubuntu) or webkitgtk6.0 (Fedora)."
  fi
  command -v ssh >/dev/null || echo "zapssh also needs OpenSSH. Install the package openssh-client (Debian, Ubuntu) or openssh-clients (Fedora, RHEL)."
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "To run it by name, add this line to your ~/.profile and log in again:"
       echo "  export PATH=\"$dir:\$PATH\"" ;;
  esac
}

main # last, so that a half-downloaded script does nothing
