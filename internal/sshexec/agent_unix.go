//go:build !windows

package sshexec

import (
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/crypto/ssh/agent"
)

var forwardedSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

// privateDir creates a folder only this user can enter. Unix sockets have a
// path limit of about 100 bytes, so a long temporary folder is avoided.
func privateDir() (string, error) {
	for _, base := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()} {
		if base == "" || len(base) > 70 {
			continue
		}
		if dir, err := os.MkdirTemp(base, "velosh-"); err == nil {
			return dir, nil
		}
	}
	return os.MkdirTemp("/tmp", "velosh-")
}

func serveAgent(a agent.Agent, dir string) (string, func(), error) {
	path := filepath.Join(dir, "agent")
	l, err := net.Listen("unix", path)
	if err != nil {
		return "", nil, err
	}
	go acceptLoop(l, a)
	return path, func() { l.Close() }, nil
}
