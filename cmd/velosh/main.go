// Command velosh is a fast SSH client for teams that keep access in Vault or OpenBao.
package main

import (
	"os"

	"velosh/internal/cli"
	"velosh/internal/sshexec"
)

func main() {
	if code, done := sshexec.HelperMain(); done {
		os.Exit(code)
	}
	os.Exit(cli.Main(os.Args[1:]))
}
