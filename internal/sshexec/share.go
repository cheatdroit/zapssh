package sshexec

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Reuse runs a session over a connection that is already open. ok is false if
// there is none, in which case nothing has been sent and Run should be used.
func Reuse(ctx context.Context, o Options) (res Result, ok bool, err error) {
	c, err := net.DialTimeout("unix", o.SharePath, time.Second)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return res, false, nil
		}
		_ = os.Remove(o.SharePath) // left behind by a connection that died
		return res, false, nil
	}
	c.Close()
	sshPath, err := FindSSH()
	if err != nil {
		return res, false, err
	}
	dir, err := privateDir()
	if err != nil {
		return res, false, err
	}
	defer os.RemoveAll(dir)
	// If the connection closes at this very moment, ssh would open a new one.
	// This makes that attempt fail and leave a mark instead.
	missed := filepath.Join(dir, "missed")
	cfg := fmt.Sprintf("Host %s\n  HostName zapssh.invalid\n  ControlMaster no\n  ControlPath %s\n  ProxyCommand touch '%s'\n",
		targetAlias, configPath(o.SharePath), strings.ReplaceAll(missed, "%", "%%"))
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		return res, false, err
	}
	if o.Terminal != nil {
		o.Terminal.Connected()
	}
	res, err = runSSH(ctx, exec.Command(sshPath, sshArgs(path, o)...), o, nil)
	if _, serr := os.Stat(missed); serr == nil {
		return Result{}, false, nil
	}
	res.Connected = true
	return res, true, err
}

// StopSharing stops new sessions from using an open connection. Running ones
// continue, and the connection closes after the last.
func StopSharing(path string) {
	sshPath, err := FindSSH()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, sshPath, "-F", "none", "-o", "ControlPath="+configPath(path), "-O", "stop", targetAlias).Run()
}
