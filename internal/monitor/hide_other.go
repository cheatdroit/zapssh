//go:build !windows

package monitor

import "os/exec"

func hide(*exec.Cmd) {}
