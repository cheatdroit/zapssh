# Set up velosh with your Vault

This takes an administrator about 15 minutes. Afterwards a teammate only needs the Vault address and their login.

The guide sets up one environment, `production`, with one server. It works with HashiCorp Vault and OpenBao; for OpenBao, type `bao` instead of `vault`.

You need:

- a Vault you can administer, and the `vault` command logged in to it
- a KV version 2 secrets engine at `secret/`. If you don't have one: `vault secrets enable -path=secret kv-v2`
- `sudo` on the server

Already using other paths? See [Different paths](#different-paths).

## 1. Let Vault sign logins

Create a signing key for SSH:

<!-- run: vault -->
```bash
vault secrets enable ssh
vault write ssh/config/ca generate_signing_key=true key_type=ed25519
```

If Vault says the path is already in use, someone has set this up before. Check with them before changing it.

Then create a role. It allows logins to servers that accept the name `production-deploy`:

<!-- run: vault -->
```bash
vault write ssh/roles/production - <<'JSON'
{"key_type": "ca", "allow_user_certificates": true,
 "allowed_users": "production-deploy",
 "allowed_extensions": "permit-pty",
 "default_extensions": {"permit-pty": ""},
 "ttl": "2m", "max_ttl": "5m"}
JSON
```

> **Use a different name in every environment.** A certificate works on every server that accepts its name. If UAT and production both accept `deploy`, anyone with UAT access can log in to production.

## 2. Decide who may do what

This policy is for people who connect:

<!-- run: vault -->
```bash
vault policy write velosh-production - <<'HCL'
path "secret/metadata/velosh/inventory/"           { capabilities = ["list"] }
path "secret/data/velosh/inventory/production"     { capabilities = ["read"] }
path "secret/data/velosh/credentials/production/*" { capabilities = ["read"] }
path "ssh/sign/production"                         { capabilities = ["update"] }
HCL
```

This one is for people who also manage the server list. Give it to few people: whoever can edit the list can point a server's name at another machine.

<!-- run: vault -->
```bash
vault policy write velosh-production-admin - <<'HCL'
path "secret/data/velosh/inventory/production"         { capabilities = ["create", "read", "update"] }
path "secret/data/velosh/credentials/production/*"     { capabilities = ["create", "read", "update", "delete"] }
path "secret/metadata/velosh/credentials/production/*" { capabilities = ["delete"] }
HCL
```

## 3. Create the users

Turn on username and password logins. If they are already on, skip this:

<!-- run: vault -->
```bash
vault auth enable userpass
```

Create yourself as an administrator, here called `ravi`. The command makes a password and shows it once:

<!-- run: vault -->
```bash
PASSWORD=$(openssl rand -base64 18); echo "ravi's password: $PASSWORD"
printf %s "$PASSWORD" | vault write auth/userpass/users/ravi password=- \
  token_policies=velosh-production,velosh-production-admin token_ttl=8h token_max_ttl=8h
```

And a teammate, `asha`, who may only connect:

<!-- run: vault -->
```bash
PASSWORD=$(openssl rand -base64 18); echo "asha's password: $PASSWORD"
printf %s "$PASSWORD" | vault write auth/userpass/users/asha password=- \
  token_policies=velosh-production token_ttl=8h token_max_ttl=8h
```

## 4. Prepare each server

Run this **on the server**. Replace the address with your Vault's, and `deploy` with the Linux user that people log in as. That user must already exist.

<!-- run: server -->
```bash
curl -fsS https://vault.example.com:8200/v1/ssh/public_key | sudo tee /etc/ssh/vault-ca.pub
sudo mkdir -p /etc/ssh/auth_principals
echo production-deploy | sudo tee /etc/ssh/auth_principals/deploy
printf 'TrustedUserCAKeys /etc/ssh/vault-ca.pub\nAuthorizedPrincipalsFile /etc/ssh/auth_principals/%%u\n' | sudo tee /etc/ssh/sshd_config.d/velosh.conf
sudo chmod 755 /etc/ssh/auth_principals
sudo chmod 644 /etc/ssh/auth_principals/deploy /etc/ssh/vault-ca.pub
sudo sshd -t && sudo systemctl reload ssh || sudo systemctl reload sshd
```

Existing keys and passwords keep working, so you can't lock yourself out with this. If the server has no `/etc/ssh/sshd_config.d` folder, add the two settings to `/etc/ssh/sshd_config` instead.

Then show the server's own key, which you need in the next step:

<!-- run: server -->
```bash
cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub
```

## 5. Add the server to the list

On your own computer, log in as `ravi`:

<!-- run: ravi -->
```bash
velosh login --address https://vault.example.com:8200 --username ravi
```

It says that no server list was found. That is right: adding the first server creates it.

<!-- run: ravi -->
```bash
velosh add web-01 --env production --host 203.0.113.10 --user deploy --principal production-deploy --host-key 'ssh-ed25519 AAAA...'
```

With the host key in the list, nobody has to answer "Are you sure you want to continue connecting?", and nobody can be sent to a fake server.

<!-- run: ravi -->
```bash
velosh connect web-01
```

## 6. Tell your team

Send them three things: the [install command](../README.md#install), the Vault address, and their username and password. They run:

<!-- run: asha -->
```bash
velosh login --address https://vault.example.com:8200 --username asha
```

<!-- run: asha -->
```bash
velosh
```

## More

### Servers behind a bastion

A bastion gets its own role and its own name, so that access to it is separate:

<!-- run: vault -->
```bash
vault write ssh/roles/production-bastion - <<'JSON'
{"key_type": "ca", "allow_user_certificates": true,
 "allowed_users": "production-bastion",
 "allowed_extensions": "permit-port-forwarding",
 "default_extensions": {"permit-port-forwarding": ""},
 "ttl": "2m", "max_ttl": "5m"}
JSON
```

1. Add `path "ssh/sign/production-bastion" { capabilities = ["update"] }` to the `velosh-production` policy.
2. Prepare the bastion as in step 4, with `production-bastion` in place of `production-deploy`.
3. Add it, then name it in the servers behind it:

```bash
velosh add gateway --env production --host 203.0.113.9 --user deploy --principal production-bastion --role production-bastion
```

```bash
velosh add db-01 --env production --host 10.0.1.20 --user deploy --principal production-deploy --bastion gateway
```

### Servers that need a password or a private key

These need no step 4. velosh asks for the password and stores it in Vault. People who connect are never asked for it:

<!-- run: ravi -->
```bash
velosh add old-01 --env production --host 203.0.113.11 --user root --login vault-password
```

```bash
velosh add ec2-01 --env production --host 203.0.113.12 --user ubuntu --login vault-key --import-key ~/.ssh/ec2.pem
```

Anyone allowed to connect can also read that password or key from Vault. Use certificates where you can.

### Another environment

Repeat steps 1 (only the role), 2, 4 and 5 with the new name instead of `production`, and add its policy to the users who need it.

### Removing someone

<!-- run: remove -->
```bash
vault delete auth/userpass/users/asha
```

This stops new logins, but a login they already have can last up to 8 hours. To end it now, also revoke their tokens:

<!-- run: remove -->
```bash
vault token revoke -mode=path auth/userpass/login/asha
```

Sessions that are already open continue until they are closed.

### Different paths

If your Vault uses other paths, each person sets them in velosh's `config.yaml`, in `~/.config/velosh` on Linux and `%AppData%\velosh` on Windows:

```yaml
address: https://vault.example.com:8200
auth_mount: userpass
kv_mount: secret
ssh_mount: ssh
prefix: velosh
```

## If it doesn't work

| Message | Likely cause |
|---|---|
| `your account may not list servers` | The policy from step 2 isn't on the user, or `secret/metadata/velosh/inventory/` lost its final `/` |
| `your account isn't allowed to connect` | `ssh/sign/production` is missing from the policy, or `--principal` isn't in the role's `allowed_users` |
| `Permission denied (publickey)` | Vault agreed but the server refused. Check step 4: the name in `/etc/ssh/auth_principals/<user>` must equal `--principal`, and only root may be able to change that file. The server's log says why: `sudo journalctl -u ssh` |
| `Vault has no SSH role` | The role's name differs from the environment's. Name it with `--role` |
