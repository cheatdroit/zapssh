# zapssh

![Two servers side by side in the zapssh app](docs/app.png)

Fast SSH for teams that keep access in HashiCorp Vault or OpenBao. Log in once, see the servers you may use, and connect. No shared keys, no server passwords, and no separate `vault` CLI.

- **Without Vault:** type a server's password once. After that, zapssh logs you in.
- **With Vault or OpenBao:** log in once in the morning. Your team's servers appear, and connecting needs nothing more for 8 hours.
- **An app, a terminal window and commands:** use whichever you like. They share the same servers and logins.
- **Fast:** in a terminal, the list opens in about 30 ms, and going back to a server you just used takes about 20 ms on Linux.

**Status: early development.** The app is new. It has no file browser and no tunnels yet; both are next.

## Install

zapssh needs OpenSSH 8.4 or newer, which Linux and current Windows include. Neither installer needs administrator rights.

These commands work once the first full version is released. Until then, take a test version from the [releases page](https://github.com/cheatdroit/zapssh/releases) or build it as in [Try the demo](#try-the-demo).

Linux:

```bash
curl -fsSL https://github.com/cheatdroit/zapssh/releases/latest/download/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://github.com/cheatdroit/zapssh/releases/latest/download/install.ps1 | iex
```

Then open **zapssh** from the Start menu or your applications menu.

The app shows its page with a part of the system: WebView2, which current Windows includes, or WebKitGTK 6.0 on Linux (the package `libwebkitgtk-6.0-4` on Debian and Ubuntu, `webkitgtk6.0` on Fedora).

There are also plain archives and `.deb` and `.rpm` packages on the [releases page](https://github.com/cheatdroit/zapssh/releases). The package `zapssh-desktop` is the app, and `zapssh` has the commands. To update, install again.

To check that a file you downloaded was built from this source:

```bash
gh attestation verify zapssh_linux_amd64.deb --repo cheatdroit/zapssh
```

To uninstall, run `zapssh logout`, then delete `~/.local/bin/zapssh`, `~/.local/bin/zapssh-desktop` and `~/.local/share/applications/zapssh.desktop` on Linux, or `%LocalAppData%\Programs\zapssh`, `%LocalAppData%\zapssh` and the Start menu entry on Windows. Your settings and personal servers are in `~/.config/zapssh` or `%AppData%\zapssh`.

## The app

Home shows your favourites and the servers you used last. Click one to connect, or right-click it to edit it, to remove it, or to open it beside the current session. The star marks a favourite.

- **Tabs and splits:** a tab holds up to four sessions beside each other. **Split** opens another one, and **Type in all** types in all of them at once.
- **How busy the server is:** the line at the bottom shows its processor, memory, network, disks, users and the time since it started. This needs a Linux server, and can be turned off in the settings.
- **Copy and paste:** marking text copies it, and the right mouse button pastes. Pasting several lines asks first if the server would run them at once.
- **Easier to read:** the settings have a light and a dark theme, a size for the interface and one for the terminal, and support for screen readers.
- **Colours:** production servers are red, so it is harder to type in the wrong one.

| Key | Action |
|---|---|
| Ctrl+Shift+K | Search, or type `user@host` |
| Ctrl+Shift+N | Add a server |
| Ctrl+Shift+H | Home |
| Ctrl+Shift+E | Go to the server list, then use the arrow keys |
| Ctrl+Shift+D | Split the tab |
| Ctrl+Shift+W | Close the session |
| Ctrl+Tab, Alt+1 to Alt+9 | Change tab |
| Ctrl+Shift+C, Ctrl+Shift+V | Copy, paste |
| Ctrl+Shift+B | Hide or show the servers |
| Ctrl+Plus, Ctrl+Minus | Text size |

Every other key goes to the server.

## In a terminal: servers on the left, sessions on the right

Run `zapssh` on its own:

```bash
zapssh
```

![The server list beside two open sessions](docs/tui.png)

Type to search, and press Enter or double-click to connect. Each session opens in its own tab, and the list stays beside it.

In the list:

| Key | Action |
|---|---|
| Enter | Connect in a new tab |
| Ctrl+N, Ctrl+E, Ctrl+D | Add, edit, remove a server |
| Ctrl+L | Log in to Vault |
| Ctrl+R | Refresh |
| Ctrl+W | Close the current tab |
| Ctrl+B | Hide the list while you type in a session |
| Esc | Clear the search, then quit |

In a session, every key goes to the server except these:

| Key | Action |
|---|---|
| F12 | Go to the list, and back |
| Alt+1 to Alt+9 | Go to that tab |
| Shift+PgUp, Shift+PgDn, mouse wheel | Scroll |
| Drag with the mouse | Copy the text |

Copying needs a terminal that lets programs use the clipboard, such as Windows Terminal. In others, hold Shift while you drag to use the terminal's own copying. Paste as you normally do in your terminal.

To use a session without the list around it, connect from the command line: `zapssh connect my-server`.

On Linux, a server you connected to stays open in the background for 5 minutes after you leave it, so the next connection skips the login. `zapssh logout` ends this for shared servers. To turn it off, put `reuse_connections: false` in zapssh's `config.yaml`.

## Use it without Vault

Add a server and connect. You type the password once; after it works, it is saved in your system's keychain.

```bash
zapssh add my-server --host 192.168.1.20 --user admin
```

```bash
zapssh connect my-server
```

To use a key file instead of a password:

```bash
zapssh add my-ec2 --host 203.0.113.7 --user ubuntu --key-file ~/.ssh/my-ec2.pem
```

`zapssh forget my-server` deletes a saved password, and `zapssh remove my-server` removes the server. On Linux without a desktop keychain, such as WSL, passwords are remembered for 8 hours or until restart.

## Use it with your own Vault

An administrator follows [the setup guide](docs/vault-setup.md) once, which takes about 15 minutes. After that, each teammate only needs this:

```bash
zapssh login --address https://vault.example.com:8200
```

```bash
zapssh
```

## Try the demo

The demo runs a small Vault and four SSH servers on your computer.

You need Go 1.26 or newer, Docker, and OpenSSH.

```bash
docker compose -f demo/compose.yaml up -d --build
```

```bash
go build ./cmd/zapssh
```

Log in with username `asha` and password `demo`:

```bash
./zapssh login --address http://127.0.0.1:18200
```

```bash
./zapssh list
```

```bash
./zapssh connect web-01
```

`db-01` can only be reached through the bastion, which happens automatically:

```bash
./zapssh connect db-01
```

`old-01` only accepts a password. zapssh fetches it from Vault, so you are not asked:

```bash
./zapssh connect old-01
```

To try the app with the demo, build it, start it, and sign in to `http://127.0.0.1:18200`. On Linux:

```bash
CGO_ENABLED=0 go build -tags desktop,purego,production ./cmd/zapssh-desktop
```

On Windows:

```powershell
go build -tags production -ldflags "-H windowsgui" ./cmd/zapssh-desktop
```

`asha` has no production access, so Vault refuses this:

```bash
./zapssh connect production/web-01
```

If `list` finds no server list, the demo is still starting; try again in a few seconds. To remove the demo:

```bash
docker compose -f demo/compose.yaml down -v
```

## Speed

`zapssh list` reads a local copy of the server list, so it is instant. The copy is refreshed after 5 minutes; use `zapssh list --refresh` to see a change sooner. Connecting always checks the server's entry with Vault, so an old copy never decides where you connect.

## Security

- Each connection uses a new key and a certificate valid for about two minutes. Both stay in memory.
- The Vault login lasts at most 8 hours. It is kept in Windows Credential Manager, the Linux desktop keychain, or the Linux kernel keyring, never in a file.
- The local copy of the server list contains names, addresses and users, but no credentials. `logout` deletes it.
- To show how busy a server is, the app opens a second connection that runs a small script. It only reads, installs nothing, and never asks you anything.
- A password is sent only after the server's identity is verified, and saved only after it has worked.
- A changed host key always stops the connection.

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). [DESIGN.md](DESIGN.md) explains how zapssh works and why.

## License

Apache-2.0
