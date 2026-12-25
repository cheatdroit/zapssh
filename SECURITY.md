# Security policy

velosh handles passwords, keys and Vault logins, so please report problems privately.

## Report a vulnerability

Use **Security → Report a vulnerability** on this repository's GitHub page. Please do not open a public issue.

Say which version you use (`velosh --version`), your operating system, and how to reproduce it. Never include real passwords, keys or tokens.

velosh is maintained by volunteers. We aim to answer within a week, and to publish a fix and an advisory before details become public. You will be credited unless you prefer not to be.

## Supported versions

Only the latest release gets security fixes.

## What counts

For example:

- a password, key or token ends up in a file, log, process argument or on the wrong server
- a server list entry makes velosh run a command or change ssh's options
- connecting to a server whose identity did not match
- a login that still works after `velosh logout`

These are known limits, not vulnerabilities:

- Malicious software already running as you can use your login.
- Someone allowed to use a password or key stored in Vault can also read it.
- A session that is already open continues after access is removed. On Linux, a connection can be reused for up to 5 minutes after its last session.

[DESIGN.md](DESIGN.md#security) explains the design.
