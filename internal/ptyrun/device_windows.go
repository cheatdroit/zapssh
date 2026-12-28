package ptyrun

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/charmbracelet/x/xpty"
)

// Reading does not end by itself here, so this delays every end.
const lastOutput = 100 * time.Millisecond

type winDevice struct {
	*xpty.ConPty
	once sync.Once
}

// Close may be called again; closing a console twice is not allowed.
func (d *winDevice) Close() (err error) {
	d.once.Do(func() { err = d.ConPty.Close() })
	return err
}

func start(cmd *exec.Cmd, w, h int) (device, error) {
	c, err := xpty.NewConPty(w, h)
	if err != nil {
		return nil, err
	}
	if err := c.Start(cmd); err != nil {
		_ = c.Close()
		return nil, err
	}
	return &winDevice{ConPty: c}, nil
}

func wait(cmd *exec.Cmd) error { return xpty.WaitProcess(context.Background(), cmd) }
