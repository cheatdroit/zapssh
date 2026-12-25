package pane

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/charmbracelet/x/xpty"
)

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

// closeAfter gives the console a moment to pass on its last output. Unlike on
// Linux, reading does not end by itself.
func closeAfter(pr *process) {
	pr.readFor(100 * time.Millisecond)
	pr.close()
}
