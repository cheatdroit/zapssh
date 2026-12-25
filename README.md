# velosh

Fast SSH for teams that keep access in HashiCorp Vault or OpenBao. Log in once, see the servers you may use, and connect. No shared keys, no server passwords, and no separate `vault` CLI.

**Status: early development.** Certificate logins work, directly and through a bastion. There is no TUI and no password support yet. See [DESIGN.md](DESIGN.md) for the plan.

## Try it

You need Go 1.26 or newer, Docker, and OpenSSH.

```bash
docker compose -f demo/compose.yaml up -d --build
```

```bash
go build ./cmd/velosh
```

Log in with username `asha` and password `demo`:

```bash
./velosh login --address http://127.0.0.1:18200
```

```bash
./velosh list
```

```bash
./velosh connect web-01
```

`db-01` can only be reached through the bastion, which happens automatically:

```bash
./velosh connect db-01
```

`asha` has no production access, so Vault refuses this:

```bash
./velosh connect production/web-01
```

If `list` finds no server list, the demo is still starting; try again in a few seconds. To remove the demo:

```bash
docker compose -f demo/compose.yaml down -v
```

## Use it with your own Vault

[demo/setup.sh](demo/setup.sh) contains every Vault step: signing roles, the server list, a policy and a user. [demo/sshd/sshd_config](demo/sshd/sshd_config) shows what each server needs. [DESIGN.md](DESIGN.md#access-control) explains why environments need separate principals.

## Speed

`velosh list` reads a local copy of the server list, so it is instant. The copy is refreshed after 5 minutes; use `velosh list --refresh` to see a change sooner. Connecting always checks the server's entry with Vault, so an old copy never decides where you connect.

## Security

- Each connection uses a new key and a certificate valid for about two minutes. Both stay in memory.
- The Vault login lasts at most 8 hours. It is kept in Windows Credential Manager, the Linux desktop keychain, or the Linux kernel keyring, never in a file.
- The local copy of the server list contains names, addresses and users, but no credentials. `logout` deletes it.
- A changed host key always stops the connection.

## License

Apache-2.0
