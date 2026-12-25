//go:build !windows

package sshexec

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
)

var forwardedSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

const (
	defaultUserAgent = ""
	// The shell expands the variable, so any path works.
	connectedCommand = `"$` + envSelf + `" ` + connectedArg
)

// privateDir creates a folder only this user can enter. Unix sockets have a
// path limit of about 100 bytes, so a long temporary folder is avoided.
func privateDir() (string, error) {
	for _, base := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()} {
		if base == "" || len(base) > 70 {
			continue
		}
		if dir, err := os.MkdirTemp(base, "zapssh-"); err == nil {
			return dir, nil
		}
	}
	return os.MkdirTemp("/tmp", "zapssh-")
}

func listen(dir, name string) (net.Listener, string, error) {
	path := filepath.Join(dir, name)
	l, err := net.Listen("unix", path)
	return l, path, err
}

// endProcess lets ssh close its bastion connection before it exits.
func endProcess(p *os.Process) { _ = p.Signal(syscall.SIGTERM) }

func dial(path string) (net.Conn, error) { return net.Dial("unix", path) }

// endedByCtrlC recognises Ctrl+C typed before ssh had the terminal to itself.
func endedByCtrlC(s *os.ProcessState) bool {
	w, ok := s.Sys().(syscall.WaitStatus)
	return ok && w.Signaled() && w.Signal() == syscall.SIGINT
}
