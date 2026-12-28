# Contributing

You need Go, OpenSSH and, for the demo, Docker. The tests start their own SSH servers and a pretend Vault:

```bash
go test ./...
```

The app builds on Windows as it is, and on Linux with build tags:

```bash
CGO_ENABLED=0 go build -tags desktop,purego,production ./cmd/zapssh-desktop
```

To work on its page in a browser, use the tag `server` in place of `production`, start it, and open the address it prints. Copying and choosing files work only in the app.

To try a change against real servers, use the [demo](README.md#try-the-demo).

- [DESIGN.md](DESIGN.md#code-structure) shows where code belongs. In short: the commands, the TUI and the app only collect input and show results; decisions go in `internal/app` or `internal/inventory`.
- For a new feature, open an issue first. zapssh stays small on purpose.
- Every bug fix comes with a test that fails without it.
- Commands in [docs/vault-setup.md](docs/vault-setup.md) marked with `<!-- run: ... -->` are run by `scripts/test-guide.sh`.
- Report security problems as described in [SECURITY.md](SECURITY.md), not in an issue.

The tests on GitHub don't start by themselves. Before merging a change, run them on its branch with **Actions → CI → Run workflow**.

## Making a release

1. On GitHub, open **Actions → Release → Run workflow** and enter a version such as `v0.1.0`. A version such as `v0.1.0-rc.1` is a test version that "latest" links skip.
2. GitHub runs every test on Linux and Windows. If they pass, it tags the version and builds a draft release.
3. Check the draft and press **Publish**. The install commands use the new version from that moment.
