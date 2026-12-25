#!/bin/sh
# Prepares the demo OpenBao server. The same steps apply to a real one.
set -eu

until bao status >/dev/null 2>&1; do sleep 0.3; done
for h in web bastion db old; do until [ -s "/shared/$h.pub" ]; do sleep 0.3; done; done

# Certificate signing: one role per environment, plus one for its bastion.
bao secrets list | grep -q '^ssh/' || {
  bao secrets enable ssh
  bao write ssh/config/ca generate_signing_key=true key_type=ed25519 >/dev/null
}
bao read -field=public_key ssh/config/ca > /shared/ca.pub

role() { # name principal extension
  bao write "ssh/roles/$1" - <<JSON
{"key_type": "ca", "allow_user_certificates": true, "allowed_users": "$2",
 "allowed_extensions": "$3", "default_extensions": {"$3": ""},
 "ttl": "2m", "max_ttl": "5m"}
JSON
}
role uat uat-deploy permit-pty
role uat-bastion uat-bastion permit-port-forwarding
role production production-deploy permit-pty

key() { cut -d' ' -f1,2 "/shared/$1.pub"; }
bao kv put -mount=secret velosh/inventory/uat - <<JSON
{"version": 1, "servers": {
  "web-01": {"host": "127.0.0.1", "port": 12201, "user": "deploy", "auth": "certificate",
             "principal": "uat-deploy", "host_key": "$(key web)"},
  "db-01":  {"host": "db", "user": "deploy", "auth": "certificate",
             "principal": "uat-deploy", "bastion": "gateway", "host_key": "$(key db)"},
  "gateway": {"host": "127.0.0.1", "port": 12200, "user": "deploy", "auth": "certificate",
             "principal": "uat-bastion", "role": "uat-bastion", "host_key": "$(key bastion)"},
  "old-01": {"host": "127.0.0.1", "port": 12202, "user": "deploy", "auth": "vault-password",
             "host_key": "$(key old)"}
}}
JSON
# The password of the older server. velosh fetches it for each connection.
bao kv put -mount=secret velosh/credentials/uat/old-01 password=demo-old
bao kv put -mount=secret velosh/inventory/production - <<JSON
{"version": 1, "servers": {
  "web-01": {"host": "127.0.0.1", "port": 12201, "user": "deploy", "auth": "certificate",
             "principal": "production-deploy", "host_key": "$(key web)"}
}}
JSON

# asha may use uat, and must not be able to use production.
bao policy write velosh-uat - <<'HCL'
path "secret/metadata/velosh/inventory/"  { capabilities = ["list"] }
path "secret/data/velosh/inventory/uat"   { capabilities = ["read"] }
path "secret/data/velosh/credentials/uat/*" { capabilities = ["read"] }
path "ssh/sign/uat"                       { capabilities = ["update"] }
path "ssh/sign/uat-bastion"               { capabilities = ["update"] }
HCL
bao auth list | grep -q '^userpass/' || bao auth enable userpass
bao write auth/userpass/users/asha password=demo token_policies=velosh-uat \
  token_ttl=8h token_max_ttl=8h

echo "The demo is ready."
