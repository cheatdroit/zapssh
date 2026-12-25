// Command velosh is a fast SSH client for teams that keep access in Vault or OpenBao.
package main

import (
	"os"

	"velosh/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }
