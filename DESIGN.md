# zapssh: v0.1 design

Status: implemented, 2026-12-25; automatic tests pass on Linux and Windows.

## Summary

`zapssh` is a single-binary terminal SSH client for teams that keep access in HashiCorp Vault or OpenBao. A new teammate installs it, enters the Vault address, logs in once, and sees the servers they are allowed to use. Connecting takes no password, no shared key and no separate `vault` CLI.

It also works for one person without Vault: type a server's password once, and it is saved in the operating system's keychain.

It must feel instant. [Speed](#speed) sets the limits.

**v0.1 is done when** someone new can clone the repository, start the demo, log in, and connect to a certificate server and a password server, directly and through a bastion, within five minutes.

## Who it is for

1. **A small operations team already running Vault or OpenBao.** This is the main user. Where a choice favours one group, it favours them.
2. **One person with a handful of servers and no Vault.** They try the tool alone and later bring it to a team.

The closest existing tool is [purple](https://github.com/erickochen/purple), which signs Vault certificates but needs the `vault` CLI installed and logged in separately. The difference here is built-in login, a server list shared through Vault, OpenBao support and Windows support. Several SSH tools are already called "hop", so names built on that word are best avoided.

## Scope

| In v0.1 | Not in v0.1 |
|---|---|
| Vault/OpenBao login with username and password | OIDC login (first item for v0.2), LDAP, AppRole |
| One login lasting up to 8 hours | AWS, CyberArk and other providers |
| Short-lived SSH certificates | Automatic credential rotation |
| Passwords and private keys stored in Vault KV v2 | File browser, tunnels |
| Bastions (jump hosts) | Session recording, access proxy |
| Shared server list in Vault, personal list on disk | SQLite, plugins, connection history |
| Save a password once without Vault; existing SSH keys | macOS |
| App, CLI and TUI: list, search, connect, add, edit, remove | |
| Windows and Linux | |

## Commands

```text
zapssh                     open the TUI
zapssh login               log in to Vault (asks for the address the first time)
zapssh logout              revoke the token, close reused connections
zapssh status              Vault address, user, time left, ssh version
zapssh list [text]         list or search servers; --json for scripts
zapssh connect <server> [-- command]
zapssh add | edit | remove <server>
zapssh forget <server>     delete a saved password
```

- A server's full name is `environment/name`, such as `production/web-01`. The short name works when it is unambiguous; otherwise the command lists the matches and stops.
- `add` writes to the personal list unless `--env production` is given. Personal servers use the environment name `personal`, which is reserved.
- Shared servers may use `certificate`, `vault-password`, `vault-key` or `agent`. Personal ones may use `password` or `agent`.
- Passwords and keys are typed at a prompt or read from standard input. No flag accepts a secret, so none reaches shell history.
- `connect` returns the remote command's exit code.

## TUI

```text
zapssh                  │ 1 web-01 ×  2 db-01 ×
asha · 7h 58m left      │deploy@db:~$ uptime
Search: web_            │ 17:06:51 up 12 days
                        │deploy@db:~$ _
production              │
> ● web-01              │
    web-02              │
uat                     │
    web-01              │
                        │
deploy@10.0.1.10        │
F12 servers   Alt+1..9 tabs   Shift+PgUp scroll   Drag to copy
```

Rules, taken from problems found in lazyssh:

1. **Typing always wins.** In a text field, printable keys, Backspace and arrows only edit text. Search is focused at start, so typing filters straight away.
2. **Ctrl+H, Ctrl+I, Ctrl+J and Ctrl+M are never shortcuts.** Terminals can send the same codes for Backspace, Tab and Enter.
3. **The edit form is one page:** name, host, user, port, environment, login method and bastion. The form has no tabs.
4. **Sessions run beside the list, as in MobaXterm.** The real `ssh` runs in a terminal inside the window, one tab per session. Every key goes to the server except F12, Alt+1 to Alt+9, Shift+PgUp and Shift+PgDn.
5. **Typing never moves to another server by itself.** When a session ends, typing goes to the list, not to the next tab.
6. **An open session is never closed without a question.** A failed one stays on screen, with the reason, until it is closed.

What a server prints only reaches the inner terminal. It cannot change the real one, such as its title or clipboard.

There is no online/offline indicator. It would mean probing every server, which is slow and can look like a port scan.

## The app

`zapssh-desktop` is the same program with a page as its window. The layout follows MobaXterm: servers on the left, sessions in tabs on the right. Everything can be done with the keyboard, no state is shown by colour alone, and the interface can be enlarged separately from the terminal.

- **Wails v3** shows the page with the web view of the system, so the program stays small and needs no browser of its own. **xterm.js** is the terminal.
- **The page is plain JavaScript modules**, without a build step, frameworks or npm. It only collects input and shows results; `internal/app` decides.
- **Sessions are the real `ssh`,** as in the TUI. Its output goes to the page as bytes. The page reports what it has shown, and output waits while 256 KB are unread, so a flood never blocks the window and Ctrl+C works at once.
- **The line at the bottom** shows how busy the server is, as MobaXterm does. A second connection runs a shell script that reads `/proc`, `df` and `who` every two seconds. On Linux it shares the session's connection; Windows OpenSSH can't, so it logs in again. It uses saved logins only and never asks. If it can't work, for example because the server isn't Linux, the line shows the address instead, and it is not tried again until the server is opened anew.
- **Text from servers is never HTML.** The page may load and run only its own files, and links open in the browser, after Ctrl+click.
- **Escape codes are removed from pasted text,** because they could end the paste early and run the rest.
- **On Linux** the app loads WebKitGTK when it starts, which lets one computer build it for every system. It needs the build tag `desktop`, so `go build ./...` works without it.

Not built yet: a file browser and tunnels. RDP, VNC and X11 are not planned.

## Logging in

There are two ways to use the tool, and one installation can use both.

**Without a secrets manager: type the password once.**

1. The first connection asks for the password.
2. If the login succeeds, the password is saved in Windows Credential Manager or the Linux desktop keychain (Secret Service).
3. Later connections do not ask. If the server rejects the saved password, the tool asks again and replaces it.

A mistyped password is never saved, because saving waits for OpenSSH to report a successful login.

**With Vault or OpenBao: log in once per workday.**

1. `zapssh login` asks for the Vault username and password.
2. For the next 8 hours, connecting to any permitted server asks for nothing.
3. After 8 hours the user logs in to Vault again.

Server passwords from Vault are fetched for each connection and never saved, and the tool does not offer to save them. A password changed in Vault, or access removed there, applies to the next new connection.

Vault sets the real limit through `token_ttl=8h` and `token_max_ttl=8h`. The tool also discards its token after 8 hours if Vault allows longer. If Vault allows less, Vault wins.

**Linux without a desktop keychain**, such as WSL or a server, uses the Linux kernel keyring. It is held in memory only and expires after 8 hours or a reboot. There, personal passwords are asked for once per 8 hours instead of once. The tool never falls back to a plaintext file.

## How connecting works

The user's installed OpenSSH runs every session. The tool prepares credentials and starts `ssh`; it does not implement a terminal or the SSH protocol. OpenSSH 8.4 or newer is required.

For each connection the tool writes a temporary SSH config containing no secrets and runs `ssh -F <that file>`. This stops personal settings such as `IdentityAgent none` from breaking a connection. The personal SSH config is therefore ignored.

| Method | Where the credential comes from | How it reaches `ssh` |
|---|---|---|
| `certificate` | New key pair per connection, signed by Vault | Agent inside `zapssh`, in memory |
| `vault-key` | Private key in Vault KV | Same in-memory agent |
| `vault-password` | Password in Vault KV | One-time `SSH_ASKPASS` helper |
| `password` | Typed once, then the OS keychain | Same helper |
| `agent` | User's own keys or agent, or a named key file | Plain `ssh` |

**Certificates.** `zapssh` creates an Ed25519 key pair in memory, asks Vault to sign the public half, and offers both to `ssh` through a private agent socket (a named pipe on Windows). The private key is never written to disk. Certificates last two minutes, which only has to cover the login; an open session continues after expiry. Agent forwarding is off.

**Passwords.** `ssh` calls `zapssh` back as its askpass helper, which fetches the password over a private, single-use socket. The password never appears in arguments, environment variables or files.

OpenSSH sends every question to that helper, including "is this host key correct?". The helper itself answers only the exact password prompt of a server on the route, once per connection. Anything else is shown to the user, so an unknown server must be confirmed before its password is asked for or sent. If the helper has no answer, it stops `ssh`; otherwise `ssh` would send an empty password, which the server counts as a failed login.

A successful login is reported by OpenSSH's `LocalCommand`. Only then is a typed password saved. Saved passwords belong to a user, host and port, so editing an entry never sends an old password to a different server.

**Bastions.** A server entry can name a bastion, which is itself an entry in the same environment. OpenSSH's `ProxyJump` makes the connection, so the bastion never sees the target's credentials. Each hop has its own credential and its own strict host key check. For certificates, the tool requests two in parallel: the bastion's allows forwarding but no terminal, and the target's allows a terminal but no forwarding. v0.1 supports one bastion per server.

The generated config gives each host a plain internal name (`h0`, `h1`) because `ProxyJump` rejects `/`. When a host key is pinned it sets `HostKeyAlias` to the full server name; otherwise the user's existing `known_hosts` entries keep working. Password prompts name the server either way. If a server and its bastion would produce the same prompt, the tool refuses and asks for pinned host keys.

**Host keys.** A server entry can carry its host key, in which case it is enforced and nobody is asked. Otherwise the user's `known_hosts` applies. A changed key always stops the connection, and there is no option to skip this.

## Speed

| Action | Limit |
|---|---|
| TUI opens and accepts typing | 50 ms |
| Search result after a keypress, 1,000 servers | 16 ms |
| Time added on top of plain `ssh`, excluding the network trip to Vault | 20 ms |
| Reconnecting to a server just used (Linux) | 50 ms |

Tests enforce the search and reconnect limits; the others are measured by hand. They hold because:

1. **The list opens from a local copy**, made at login. The copy has names, addresses and users, but no secrets. The TUI refreshes it in the background. `zapssh list` asks Vault again once the copy is 5 minutes old, or at once with `--refresh`, and falls back to the copy with a warning if Vault is unreachable.
2. **Vault requests run in parallel:** fresh server entry, credential and bastion credential. `ssh` starts only if the fresh entry matches the copy; otherwise the fresh one is used.
3. **Connections are reused on Linux.** After the first connection, others to the same server share it for up to 5 minutes after the last session closes. `logout` stops new sessions from using them, and an expired or new login never matches an old connection. Open sessions continue. Until then, access removed in Vault does not affect a reused connection. A setting turns reuse off.
4. **No daemon, plugins or network checks at startup.**

Windows OpenSSH does not support connection reuse, so every Windows connection is a full login. A new connection is mostly OpenSSH and the network, which the tool cannot shorten.

## Data

### In Vault

```text
secret/zapssh/inventory/<environment>              server list, one entry per environment
secret/zapssh/credentials/<environment>/<server>   password or private key
ssh/sign/<environment>                                  certificate signing
```

Mounts and the prefix are configurable. An inventory entry:

```json
{
  "version": 1,
  "servers": {
    "web-01": {
      "host": "10.0.1.10", "port": 22, "user": "deploy",
      "auth": "certificate", "principal": "production-deploy",
      "role": "production",
      "bastion": "gateway",
      "host_key": "ssh-ed25519 AAAA..."
    }
  }
}
```

- **One entry per environment, each with its own policy.** Vault does not filter lists by what a user may read. A UAT-only user can see that `production` exists, but reading it is refused, and `zapssh` hides it.
- **`role` is the Vault SSH role that signs the certificate.** It defaults to the environment name; a bastion entry names its own, such as `production-bastion`.
- **Writes use KV v2 check-and-set.** If two people edit at once, the second is told to reload instead of overwriting the first.
- **The format has a closed set of fields.** Unknown fields are refused, and arbitrary SSH options are not supported, because an option such as `ProxyCommand` would run code on every teammate's computer.
- **Hosts and users are validated.** Values starting with `-` or containing whitespace or control characters are refused.

### On the computer

| Item | Location |
|---|---|
| Vault address, mounts, login method | Config file, mode 0600 |
| Personal server list | YAML beside it, no secrets |
| Vault token | OS keychain |
| Personal passwords | OS keychain |
| Copy of the shared server list, no secrets | Cache folder, mode 0600; deleted by `logout` |
| Vault credentials, certificates | Never stored |

`VAULT_ADDR`, `VAULT_NAMESPACE` and `VAULT_TOKEN` are honoured, which also covers scripts.

## Access control

Vault decides access. `zapssh` contains no permission rules of its own, because a user could bypass them with a modified copy.

One Vault SSH role per environment does **not** separate environments by itself. A certificate works on every server that trusts the CA and accepts its principal, so principals must differ per environment.

Vault role:

```bash
vault write ssh/roles/production - <<'JSON'
{"key_type": "ca", "allow_user_certificates": true,
 "allowed_users": "production-deploy",
 "allowed_extensions": "permit-pty",
 "default_extensions": {"permit-pty": ""},
 "ttl": "2m", "max_ttl": "5m"}
JSON
```

Bastions use a second role, `production-bastion`, with principal `production-bastion` and `permit-port-forwarding` instead of `permit-pty`.

Policy for production users:

```hcl
path "secret/metadata/zapssh/inventory/"              { capabilities = ["list"] }
path "secret/data/zapssh/inventory/production"        { capabilities = ["read"] }
path "secret/data/zapssh/credentials/production/*"    { capabilities = ["read"] }
path "ssh/sign/production"                                 { capabilities = ["update"] }
path "ssh/sign/production-bastion"                         { capabilities = ["update"] }
```

User with an 8-hour login:

```bash
printf %s "$PASSWORD" | vault write auth/userpass/users/asha password=- token_policies=production token_ttl=8h token_max_ttl=8h
```

On each production server, `sshd_config`:

```text
TrustedUserCAKeys /etc/ssh/vault-ca.pub
AuthorizedPrincipalsFile /etc/ssh/auth_principals/%u
```

and `/etc/ssh/auth_principals/deploy` contains `production-deploy`.

Only administrators get write access to the inventory. Whoever can edit it can point a server name at a different machine.

## Security

| Threat | Response |
|---|---|
| Stolen laptop | No server credentials from Vault on disk. The token expires within 8 hours and can be revoked. Personal passwords are as safe as the OS account. |
| Secrets in process list, history or logs | Never placed in arguments, environment or files. Tests check for this. |
| Fake server collecting passwords | Strict host keys; helper answers one expected prompt, once. |
| Malicious shared server list | Closed format, strict validation, no SSH options, admin-only writes. |
| UAT user reaching production | Separate policies and principals. |

**What it does not protect against:**

- Someone allowed to use a stored password or key can also extract it. Certificates avoid sharing one, so they are the recommended method.
- Malware running as the user can use their token while it is valid.
- Certificate expiry does not end an open session.
- Vault records that a certificate was issued, not that a connection happened. The server's SSH log records the certificate ID, which includes the Vault login name, so the two can be matched. The tool will not claim to provide full session auditing.

## Code structure

```text
cmd/zapssh/            the commands and the TUI; also acts as the askpass helper
cmd/zapssh-desktop/    the app; the same helper, the window, and the test that uses it
internal/cli/          Cobra commands
internal/tui/          Bubble Tea screens
internal/desktop/      the app: what its page may call, sessions, and the page itself (web/)
internal/app/          everything the CLI, TUI and app share:
  app.go                 login, logout, session
  list.go, copy.go       server list and its local copy
  find.go                from a name to a server and its bastion
  logins.go              what each login method needs from Vault
  connect.go, reuse.go   running a session, reusing connections
  edit.go, credential.go add, edit, remove; what gets stored in Vault
  personal.go            the user's own servers
  live.go, entry.go      what a window needs: status, and saving its form
internal/inventory/    server entries and their validation
internal/vault/        login, tokens, KV, signing
internal/pane/         a terminal inside the TUI, for sessions and their questions
internal/ptyrun/       runs a program in a terminal device, on both systems
internal/monitor/      how busy a server is: the script and reading its output
internal/sshexec/      temporary config, agent, askpass, running ssh
internal/keychain/     Windows, Linux desktop and kernel keyring storage
internal/tty/          questions at the terminal
internal/config/       settings file
internal/sshtest/      an SSH server for the tests
demo/                  Docker Compose: OpenBao, a bastion and SSH servers
```

Rules that keep it reusable:

- **Dependencies point one way:** `cli`, `tui` and `desktop` use `app`; `app` uses the packages below it; those never use `app`.
- **A rule lives in one place.** The CLI, TUI and app only collect input and show results. If two of them need the same decision, it belongs in `app` or `inventory`.
- **No abstraction before its second use.** The login methods are one `switch` in `logins.go`.

There is no general provider framework yet. AWS support should shape that interface when it is actually built.

**Libraries:** Go, Cobra, Bubble Tea v2, Lip Gloss v2, Bubbles v2, CVT (the terminal in each tab of the TUI), Wails v3 and xterm.js (the app), `hashicorp/vault/api` (MPL-2.0), `zalando/go-keyring`, `golang.org/x/crypto/ssh`, `golang.org/x/sys`.

**License:** Apache-2.0.

## Error messages

Every failure says what happened and what to do next.

| Situation | Message |
|---|---|
| Token expired | Your login expired. Run `zapssh login`. |
| Vault unreachable | Can't reach Vault at `<address>`. Personal servers still work. |
| Signing refused | Your account isn't allowed to connect to `production`. Ask your Vault administrator. |
| Server rejects certificate | Vault issued a certificate but `web-01` refused it. Check its trusted CA and principals. |
| Host key changed | The identity of `web-01` changed. Not connecting. |

## Testing

- **Unit:** validation, name matching, inventory conflicts, askpass prompt matching.
- **Integration, before every release:** real OpenSSH servers against both Vault and OpenBao, for every login method, directly and through a bastion, and every refusal in [Access control](#access-control).
- **Leak test:** connect using a marker secret, then search process arguments, environment, temporary files and output for it.
- **TUI:** Backspace sent as both `0x08` and `0x7f` must delete a character in every field.
- **Terminal prompts:** an interrupted question must stop reading and restore the terminal, or it takes keys meant for the TUI.
- **Speed:** the limits in [Speed](#speed).
- **The app:** `TestUI` in `cmd/zapssh-desktop` uses the real program on Windows: it adds a server, answers the questions, types, splits the tab and leaves.
- **Platforms:** Windows and Linux.

## Build order

Steps 1 to 4 are written, and their tests pass on Linux and Windows.

The form in step 4 uses the Bubbles text input directly instead of Huh, so that every key's meaning inside a field is ours to decide.

Step 5 is prepared: installers, packages, the setup guide and the security policy. CI runs the installers on both systems and follows the setup guide command by command, on OpenBao and Vault. Still open: using the TUI by hand on Windows, and the five-minute test with someone new. winget and Scoop come after the first release, because both need a published one.

| Step | Result | Done when |
|---|---|---|
| 1. Connect | Demo, Vault login, certificate `connect`, direct and through a bastion | Sessions open on Windows and Linux |
| 2. Team | 8-hour token, shared list, local copy | A new user needs only the Vault address and their login |
| 3. Passwords | Save once, Vault passwords and keys, existing SSH keys | All five methods pass, including the leak test |
| 4. TUI | List, search, form, sessions in tabs, connection reuse | Speed and Backspace tests pass; no feature is TUI-only |
| 5. Release | Installers, setup guide, security policy | The five-minute goal is met by someone new |

After step 2, show it to 5–10 people who run Vault or OpenBao before building the rest.

## What was tested for this design

Tests ran on Linux with OpenSSH 9.6 and OpenBao 2.7.4, first with a throwaway prototype. Certificate logins, bastions and the refusals below were then repeated with the step 1 code, on both OpenBao and HashiCorp Vault 2.2.3.

| Claim | Result |
|---|---|
| In-memory key and certificate can log in, even when the user's SSH config blocks agents | Works |
| UAT certificate on a production server | Refused by the server |
| UAT user asking Vault for a production role or principal | Refused by Vault |
| UAT user listing environments | Sees the name `production`; reading it is refused |
| Password through the askpass helper | Works, directly and through a bastion with a separate prompt per hop |
| Saving only after success | OpenSSH signals success; no signal after a wrong password |
| 8-hour Vault login | Token issued with an 8-hour life |
| Kernel keyring with 8-hour expiry | Accepted by Linux; not yet tested across separate logins |
| Host key question goes to the askpass helper | Confirmed, hence strict checking |
| Exit code and Vault user name in the server log | Both work |
| Certificates through a bastion | Works with separate certificates; refused if either is missing |
| Bastion options | Must be in the config file, because command-line options do not reach the bastion connection |
| Speed, all on one machine | Plain `ssh` about 180 ms; reused connection 6 ms with `ssh` alone, 15–60 ms from Enter to a prompt in the TUI; the TUI's first screen 29 ms; a search key press among 1,000 servers under 1 ms; preparing a certificate, including Vault, 3 ms; a typed key appears in a tab after about 3 ms, against 2 ms with `ssh` alone (new `ssh` versions add up to 20 ms to both on purpose) |
| Speed with 80 ms added to every Vault request | `list`: 171 ms from Vault, 6 ms from the local copy. `connect`: 450 ms before the copy, 281 ms with it. Through a bastion: 671 ms and 469 ms |
| Loading a local copy of 1,000 servers | 5 ms |

**Not tested yet:** the TUI and typed passwords in a real Windows console, Windows Credential Manager through a person's login, and the Linux desktop keychain. The tests on Windows use its own OpenSSH 9.5 and cover certificates, bastions, passwords and private keys.

## Open questions

1. **Name.** `zapssh` had no npm, PyPI, crates.io or Homebrew package, and no SSH tool by that name was found, when checked on 2026-12-25. Search trademarks and domains before launch.
2. **What if Windows OpenSSH cannot use the in-memory agent or password helper reliably?** Step 1 answers this. The fallback is Go's own SSH library on Windows, at the cost of handling the terminal ourselves.
