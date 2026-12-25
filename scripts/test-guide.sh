#!/bin/bash
# Follows docs/vault-setup.md on a new Vault and a new server, using the
# commands exactly as printed there except for the example addresses.
#   scripts/test-guide.sh openbao/openbao:2.7.4
# Needs Docker, ./velosh, and the SSH server image of the demo.
set -euo pipefail
cd "$(dirname "$0")/.."
image=$1
cli=vault; [[ $image == *openbao* ]] && cli=bao
work=$(mktemp -d)
id=velosh-guide-$cli
port=$((RANDOM % 10000 + 20000))
cleanup() {
  docker rm -f $id-vault $id-server >/dev/null 2>&1 || true
  docker network rm $id >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

docker network create $id >/dev/null
docker run -d --name $id-vault --network $id -p 127.0.0.1:$port:8200 -e SKIP_SETCAP=1 "$image" \
  server -dev -dev-root-token-id=guide -dev-listen-address=0.0.0.0:8200 >/dev/null
# A server as Ubuntu ships it, with one user who has a password.
docker run -d --name $id-server --hostname web-01 --network $id -p 127.0.0.1:$((port + 1)):22 velosh-demo-web sh -c '
  cp /usr/share/openssh/sshd_config /etc/ssh/sshd_config; rm -rf /etc/ssh/auth_principals
  ssh-keygen -q -t ed25519 -N "" -f /etc/ssh/ssh_host_ed25519_key
  echo deploy:old-password | chpasswd; exec /usr/sbin/sshd -D -e' >/dev/null

vault() { docker exec -i -e VAULT_ADDR=http://127.0.0.1:8200 -e BAO_ADDR=http://127.0.0.1:8200 -e VAULT_TOKEN=guide -e BAO_TOKEN=guide $id-vault "$cli" "$@"; }
velosh() { VELOSH_CONFIG=$work/$who/config.yaml XDG_CACHE_HOME=$work/$who ./velosh "$@"; }
export -f vault velosh
export cli id work who
for _ in {1..100}; do vault status >/dev/null 2>&1 && break; sleep 0.2; done

# Each marked block becomes a file: 01.vault, 02.server, ...
awk -v dir="$work" '
  /^<!-- run: / { kind = $3; next }
  /^```bash/ && kind { file = sprintf("%s/%02d.%s", dir, ++n, kind); next }
  /^```/ { file = ""; kind = "" }
  file { print > file }' docs/vault-setup.md

# What the server image lacks: sudo, systemd and curl.
server='sudo() { "$@"; }
systemctl() { [ "$2" = ssh ] && kill -HUP 1; }
curl() { local u=${2#http://}; exec 3<>"/dev/tcp/${u%%:*}/8200"; printf "GET /%s HTTP/1.0\r\n\r\n" "${u#*/}" >&3; sed "1,/^\r\$/d" <&3; }
'
as() { who=$1; velosh login --username "$1" < "$work/password.$1" >/dev/null; }
hostkey=
for f in "$work"/[0-9]*; do
  who=${f##*.}
  echo "--- $(basename "$f"): $(head -1 "$f")"
  case $who in
    server)
      out=$( (echo "$server"; sed "s|https://vault.example.com|http://$id-vault|" "$f") |
        docker exec -i $id-server bash -euo pipefail)
      hostkey=$out ;; # the last server block prints it
    vault)
      out=$(bash -euo pipefail "$f")
      while read -r user pw; do echo "$pw" > "$work/password.$user"; done < <(sed -n "s/^\([a-z]*\)'s password: /\1 /p" <<<"$out") ;;
    ravi | asha)
      sed -i "s|https://vault.example.com:8200|http://127.0.0.1:$port|; s|203.0.113.10|127.0.0.1 --port $((port + 1))|
        s|203.0.113.11 --user root|127.0.0.1 --port $((port + 1)) --user deploy --host-key '$hostkey'|; s|ssh-ed25519 AAAA\.\.\.|$hostkey|" "$f"
      answer=/dev/null
      grep -q 'velosh login' "$f" && answer=$work/password.$who
      grep -q 'vault-password' "$f" && { echo old-password > "$work/old"; answer=$work/old; as ravi; }
      bash -euo pipefail "$f" < "$answer" ;;
    remove)
      bash -euo pipefail "$f" ;;
  esac
  if [[ $who == asha ]] && grep -q 'velosh login' "$f"; then
    # Everything a teammate was promised, and nothing more.
    test "$(velosh connect web-01 -- hostname)" = web-01
    if velosh edit production/web-01 --port 1; then echo "asha changed the list" >&2; exit 1; fi
  fi
  if grep -q 'vault-password' "$f"; then
    as asha; test "$(velosh connect production/old-01 -- hostname)" = web-01
    as ravi; velosh remove production/old-01 --yes
    as asha
  fi
done
who=asha
if velosh list --refresh; then echo "asha still has access after being removed" >&2; exit 1; fi
echo "The guide works with $image."
