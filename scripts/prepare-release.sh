#!/bin/sh
# Creates the generated files of a release in build/.
set -eu
cd "$(dirname "$0")/.."
mkdir -p build

# The installers must know which repository they belong to.
repo=${GITHUB_REPOSITORY:-cheatdroit/zapssh}
for f in install.sh install.ps1; do sed "s|@REPO@|$repo|g" "scripts/$f" > "build/$f"; done

# The licenses of everything compiled into zapssh, on either system.
modules=$(for os in linux windows; do
  GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/zapssh
done | sort -u)
{
  echo "zapssh includes the following software."
  echo "$modules" | while read -r path version dir; do
    files=$(find "$dir" -maxdepth 1 -type f \( -iname 'licen[sc]e*' -o -iname 'copying*' -o -iname 'notice*' \) | sort)
    [ -n "$files" ] || { echo "no license file in $path" >&2; exit 1; }
    printf '\n\n======== %s %s ========\nSource: https://pkg.go.dev/%s@%s\n' "$path" "$version" "$path" "$version"
    echo "$files" | while read -r f; do echo; cat "$f"; done
  done
  printf '\n\n======== Go standard library ========\n\n'
  cat "$(go env GOROOT)/LICENSE"
} > build/THIRD_PARTY_LICENSES
