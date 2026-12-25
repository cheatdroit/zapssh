#!/bin/sh
set -eu
[ -f /etc/ssh/ssh_host_ed25519_key ] || ssh-keygen -q -t ed25519 -N '' -f /etc/ssh/ssh_host_ed25519_key
echo "$PRINCIPAL" > /etc/ssh/auth_principals/deploy
cp /etc/ssh/ssh_host_ed25519_key.pub "/shared/$(hostname).pub"
if [ -n "${PASSWORD:-}" ]; then
  echo "deploy:$PASSWORD" | chpasswd
  set -- -o PasswordAuthentication=yes
fi
exec /usr/sbin/sshd -D -e "$@"
