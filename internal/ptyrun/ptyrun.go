// Package ptyrun runs a program in a pseudo-terminal, for windows that show
// the program's output themselves.
package ptyrun

import (
	"os/exec"
	"sync"
	"time"
)

// Process is a running program and its terminal.
type Process struct {
	dev   device
	input *queue
	read  chan struct{} // closed when all output has been read
}

// device is the operating system's side of a terminal.
type device interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(w, h int) error
	Close() error
}

// Start runs cmd in a terminal of w by h characters. output is called with
// everything the program prints, in order; it may keep the bytes only until it
// returns, and while it blocks, the program waits.
func Start(cmd *exec.Cmd, w, h int, output func([]byte)) (*Process, error) {
	// This describes the new terminal, whatever the one we run in is.
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color")
	dev, err := start(cmd, w, h)
	if err != nil {
		return nil, err
	}
	p := &Process{dev: dev, input: newQueue(), read: make(chan struct{})}
	go p.input.copyTo(dev)
	go func() {
		defer close(p.read)
		buf := make([]byte, 32*1024)
		for {
			n, err := dev.Read(buf)
			if n > 0 {
				output(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	return p, nil
}

// Write sends typing to the program. It never blocks.
func (p *Process) Write(b []byte) { p.input.add(b) }

// Resize tells the program about a new size.
func (p *Process) Resize(w, h int) error { return p.dev.Resize(w, h) }

// Wait waits for cmd, which Start was called with, to end and passes on the
// last of its output.
func (p *Process) Wait(cmd *exec.Cmd) error {
	err := wait(cmd)
	// Do not wait for long: a shared connection in the background may keep
	// the terminal open.
	select {
	case <-p.read:
	case <-time.After(lastOutput):
	}
	p.Close()
	return err
}

// Close hangs up, as closing a terminal window does. It may be called again.
func (p *Process) Close() {
	p.input.close()
	_ = p.dev.Close()
}

// queue holds input until the program takes it, so typing never blocks.
type queue struct {
	mu     sync.Mutex
	more   *sync.Cond
	data   []byte
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.more = sync.NewCond(&q.mu)
	return q
}

func (q *queue) add(b []byte) {
	q.mu.Lock()
	q.data = append(q.data, b...)
	q.mu.Unlock()
	q.more.Signal()
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.more.Signal()
}

func (q *queue) copyTo(dev device) {
	for {
		q.mu.Lock()
		for len(q.data) == 0 && !q.closed {
			q.more.Wait()
		}
		b := q.data
		q.data = nil
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return
		}
		if _, err := dev.Write(b); err != nil {
			return
		}
	}
}
