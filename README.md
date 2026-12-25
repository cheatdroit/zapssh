# velosh

Fast SSH for teams that keep access in HashiCorp Vault or OpenBao. Log in once, see the servers you may use, and connect. No shared keys, no server passwords, and no separate `vault` CLI.

- **Without Vault:** type a server's password once. After that, velosh logs you in.
- **With Vault or OpenBao:** log in once in the morning. Your team's servers appear, and connecting needs nothing more for 8 hours.
- **Fast:** the list opens in about 30 ms, and going back to a server you just used takes about 20 ms on Linux.

**Status: early development.** Everything here works on Linux. There are Windows builds, but nobody has tested them yet.

## Install

velosh needs OpenSSH 8.4 or newer, which Linux and current Windows include. Neither installer needs administrator rights.

Linux:

```bash
curl -fsSL https://github.com/OWNER/velosh/releases/latest/download/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://github.com/OWNER/velosh/releases/latest/download/install.ps1 | iex
```

There are also `.deb`, `.rpm` and plain archives on the [releases page](https://github.com/OWNER/velosh/releases). To update, install again.

To check that a file you downloaded was built from this source:

```bash
gh attestation verify velosh_linux_amd64.deb --repo OWNER/velosh
```

To uninstall, run `velosh logout`, then delete `~/.local/bin/velosh` on Linux or `%LocalAppData%\Programs\velosh` on Windows. Your settings and personal servers are in `~/.config/velosh` or `%AppData%\velosh`.

## The interactive list

Run `velosh` on its own:

```bash
velosh
```

Type to search, and press Enter to connect. When you leave the server, you are back in the list.

| Key | Action |
|---|---|
| Enter | Connect |
| Ctrl+N, Ctrl+E, Ctrl+D | Add, edit, remove |
| Ctrl+L | Log in to Vault |
| Ctrl+R | Refresh |
| Esc | Clear the search, then quit |

On Linux, a server you connected to stays open in the background for 5 minutes after you leave it, so the next connection skips the login. `velosh logout` ends this for shared servers. To turn it off, put `reuse_connections: false` in velosh's `config.yaml`.

## Use it without Vault

Add a server and connect. You type the password once; after it works, it is saved in your system's keychain.

```bash
velosh add my-server --host 192.168.1.20 --user admin
```

```bash
velosh connect my-server
```

To use a key file instead of a password:

```bash
velosh add my-ec2 --host 203.0.113.7 --user ubuntu --key-file ~/.ssh/my-ec2.pem
```

`velosh forget my-server` deletes a saved password, and `velosh remove my-server` removes the server. On Linux without a desktop keychain, such as WSL, passwords are remembered for 8 hours or until restart.

## Use it with your own Vault

An administrator follows [the setup guide](docs/vault-setup.md) once, which takes about 15 minutes. After that, each teammate only needs this:

```bash
velosh login --address https://vault.example.com:8200
```

```bash
velosh
```

## Try the demo

The demo runs a small Vault and four SSH servers on your computer.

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

`old-01` only accepts a password. velosh fetches it from Vault, so you are not asked:

```bash
./velosh connect old-01
```

`asha` has no production access, so Vault refuses this:

```bash
./velosh connect production/web-01
```

If `list` finds no server list, the demo is still starting; try again in a few seconds. To remove the demo:

```bash
docker compose -f demo/compose.yaml down -v
```

## Speed

`velosh list` reads a local copy of the server list, so it is instant. The copy is refreshed after 5 minutes; use `velosh list --refresh` to see a change sooner. Connecting always checks the server's entry with Vault, so an old copy never decides where you connect.

## Security

- Each connection uses a new key and a certificate valid for about two minutes. Both stay in memory.
- The Vault login lasts at most 8 hours. It is kept in Windows Credential Manager, the Linux desktop keychain, or the Linux kernel keyring, never in a file.
- The local copy of the server list contains names, addresses and users, but no credentials. `logout` deletes it.
- A password is sent only after the server's identity is verified, and saved only after it has worked.
- A changed host key always stops the connection.

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). [DESIGN.md](DESIGN.md) explains how velosh works and why.

## License

Apache-2.0
