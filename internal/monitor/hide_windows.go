package monitor

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hide keeps Windows from opening a console window for ssh.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
