// Package pane is a terminal inside a part of the screen. It runs ssh in it,
// and asks questions there that would otherwise go to the real terminal.
package pane

import (
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"

	"github.com/cheatdroit/zapssh/internal/tty"
)

// scrollback is how many lines are kept above the screen.
const scrollback = 5000

// Pane implements sshexec.Terminal.
type Pane struct {
	emu     *cvt.SafeEmulator
	changed func() // must not block

	mu       sync.Mutex
	w, h     int
	proc     *process
	question *question
	mouse    map[ansi.Mode]bool // mouse reports the remote program asked for
	closed   bool
}

// process is one run of ssh. A refused password leads to another run in the
// same pane.
type process struct {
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

// New makes an empty pane. changed is called whenever there is something new
// to show.
func New(w, h int, changed func()) *Pane {
	w, h = max(1, w), max(1, h)
	p := &Pane{emu: cvt.NewSafeEmulator(w, h), changed: changed, w: w, h: h, mouse: map[ansi.Mode]bool{}}
	p.emu.SetScrollbackSize(scrollback)
	p.emu.SetCallbacks(cvt.Callbacks{
		EnableMode:  func(m ansi.Mode) { p.setMode(m, true) },
		DisableMode: func(m ansi.Mode) { p.setMode(m, false) },
	})
	// What the emulator sends (keys, and answers to the program's queries)
	// must always be taken at once, or it blocks.
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.emu.Read(buf)
			if err != nil {
				return
			}
			p.mu.Lock()
			if p.proc != nil {
				p.proc.input.add(buf[:n])
			}
			p.mu.Unlock()
		}
	}()
	return p
}

func (p *Pane) setMode(m ansi.Mode, on bool) {
	switch m {
	case ansi.ModeMouseX10, ansi.ModeMouseNormal, ansi.ModeMouseHighlight, ansi.ModeMouseButtonEvent, ansi.ModeMouseAnyEvent:
		p.mu.Lock()
		p.mouse[m] = on
		p.mu.Unlock()
	}
}

// Start runs cmd in the pane.
func (p *Pane) Start(cmd *exec.Cmd) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return tty.ErrCanceled
	}
	// This describes the pane, whatever the real terminal is.
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color")
	dev, err := start(cmd, p.w, p.h)
	if err != nil {
		return err
	}
	pr := &process{dev: dev, input: newQueue(), read: make(chan struct{})}
	p.proc = pr
	go pr.input.copyTo(dev)
	go func() {
		defer close(pr.read)
		buf := make([]byte, 32*1024)
		for {
			n, err := dev.Read(buf)
			if n > 0 {
				_, _ = p.emu.Write(buf[:n])
				p.changed()
			}
			if err != nil {
				return
			}
		}
	}()
	return nil
}

// Wait waits for cmd to end and shows the last of its output.
func (p *Pane) Wait(cmd *exec.Cmd) error {
	p.mu.Lock()
	pr := p.proc
	p.mu.Unlock()
	err := wait(cmd)
	// A shared connection in the background may keep the terminal open.
	closeAfter(pr)
	p.mu.Lock()
	if p.proc == pr {
		p.proc = nil
	}
	p.mu.Unlock()
	return err
}

// readFor waits until all output has been read, but not for long.
func (pr *process) readFor(d time.Duration) {
	select {
	case <-pr.read:
	case <-time.After(d):
	}
}

func (pr *process) close() {
	pr.input.close()
	_ = pr.dev.Close()
}

// Print shows text of our own.
func (p *Pane) Print(text string) {
	_, _ = p.emu.Write([]byte(strings.ReplaceAll(Clean(text), "\n", "\r\n")))
	p.changed()
}

// Reset leaves the modes a program may have been in when it was cut off.
func (p *Pane) Reset() {
	if p.emu.IsAltScreen() {
		_, _ = p.emu.Write([]byte("\x1b[?1049l"))
	}
	_, _ = p.emu.Write([]byte("\x1b[?9l\x1b[?1000l\x1b[?1001l\x1b[?1002l\x1b[?1003l\x1b[?1l\x1b[?2004l\x1b[?25h\x1b7\x1b[r\x1b8\x1b[0m"))
	if p.emu.CursorPosition().X > 0 {
		p.Print("\n")
	}
	p.changed()
}

// Clean removes control characters other than line breaks, so text from
// elsewhere cannot act on the terminal.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && (r < ' ' || r >= 0x7f && r < 0xa0) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// Resize fits the pane to a new size.
func (p *Pane) Resize(w, h int) {
	w, h = max(1, w), max(1, h)
	p.mu.Lock()
	same := w == p.w && h == p.h
	p.w, p.h = w, h
	pr := p.proc
	p.mu.Unlock()
	if same {
		return
	}
	p.emu.Resize(w, h)
	if pr != nil {
		_ = pr.dev.Resize(w, h)
	}
}

// Close ends whatever runs in the pane.
func (p *Pane) Close() {
	p.CancelAsk()
	p.mu.Lock()
	pr := p.proc
	p.closed = true
	p.mu.Unlock()
	if pr != nil {
		pr.close() // hangs up, as closing a terminal window does
	}
	_ = p.emu.Close()
}

// queue holds input until ssh takes it, so typing never blocks the screen.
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
