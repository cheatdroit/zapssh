//go:build !windows

package pane

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type unixDevice struct{ *os.File }

func (d unixDevice) Resize(w, h int) error {
	c, err := d.SyscallConn()
	if err != nil {
		return err
	}
	var rerr error
	err = c.Control(func(fd uintptr) {
		rerr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(w), Row: uint16(h)})
	})
	if err != nil {
		return err
	}
	return rerr
}

func start(cmd *exec.Cmd, w, h int) (device, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// The pty package leaves the file in blocking mode, where Close waits for
	// a read that may never end. A copy in non-blocking mode has no such limit.
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err == nil {
		err = syscall.SetNonblock(fd, true)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	return unixDevice{os.NewFile(uintptr(fd), f.Name())}, nil
}

func wait(cmd *exec.Cmd) error { return cmd.Wait() }

func closeAfter(pr *process) {
	pr.readFor(200 * time.Millisecond)
	pr.close()
}
