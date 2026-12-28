package desktop

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/ptyrun"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/tty"
)

// Conn is one terminal's connection to the page. Frames arrive in order.
type Conn interface {
	Send([]byte) error // keeps the slice
	Receive() ([]byte, error)
	Close() error
}

// The first byte of a frame says what the rest is.
const (
	frameText    = 0 // what a terminal shows, or what was typed
	frameMessage = 1 // a toPane or fromPane in JSON
)

type toPane struct {
	Ask       *ask   `json:"ask,omitempty"`
	AskDone   bool   `json:"askDone,omitempty"`
	Connected bool   `json:"connected,omitempty"`
	Ended     *ended `json:"ended,omitempty"`
}

type ask struct {
	Prompt string `json:"prompt"`
	Hide   bool   `json:"hide"`
}

type ended struct {
	Failed bool     `json:"failed"` // keep the pane open to show why
	Error  string   `json:"error"`
	Notes  []string `json:"notes"`
}

type fromPane struct {
	Open   string  `json:"open"` // the server to connect to; in the first frame only
	Cols   int     `json:"cols"`
	Rows   int     `json:"rows"`
	Read   int     `json:"read"`   // bytes of output shown since the last time
	Answer *string `json:"answer"` // to the question asked
	Cancel bool    `json:"cancel"` // the question
}

// maxUnread is how much output may be on its way to the page. Without a limit,
// a flood of text would keep scrolling long after Ctrl+C.
const maxUnread = 256 * 1024

// Sessions are the open terminals.
type Sessions struct {
	connect func(ctx context.Context, name string, t sshexec.Terminal) (app.Outcome, error)

	mu      sync.Mutex
	open    map[*terminal]context.CancelFunc
	running sync.WaitGroup
	closed  bool
}

// NewSessions has no open terminals.
func NewSessions() *Sessions {
	return &Sessions{connect: app.Live{}.Connect, open: map[*terminal]context.CancelFunc{}}
}

// Serve runs one terminal until its session ends or the page closes it.
func (s *Sessions) Serve(conn Conn) {
	defer conn.Close()
	var first fromPane
	if b, err := conn.Receive(); err != nil || len(b) == 0 || b[0] != frameMessage ||
		json.Unmarshal(b[1:], &first) != nil || first.Open == "" {
		return
	}
	t := &terminal{conn: conn, w: max(1, first.Cols), h: max(1, first.Rows)}
	t.room = sync.NewCond(&t.mu)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.open[t] = cancel
	s.running.Add(1)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.open, t)
		s.mu.Unlock()
		s.running.Done()
	}()

	go func() {
		t.receive()
		cancel()
		t.Close()
	}()
	out, err := s.connect(ctx, first.Open, t)
	e := ended{Failed: out.Failed(err)}
	if err != nil && e.Failed {
		e.Error = plain(err.Error())
	}
	for _, n := range out.Notes {
		e.Notes = append(e.Notes, plain(n))
	}
	t.message(toPane{Ended: &e})
}

// Open is the number of sessions that have not ended.
func (s *Sessions) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.open)
}

// Close ends every session and gives them a moment to clean up.
func (s *Sessions) Close() {
	s.mu.Lock()
	s.closed = true
	for t, cancel := range s.open {
		cancel()
		t.Close()
	}
	s.mu.Unlock()
	waitBriefly(&s.running)
}

// terminal is a pane of the page. It implements sshexec.Terminal.
type terminal struct {
	conn Conn

	mu     sync.Mutex
	room   *sync.Cond // unread went down, or closed
	w, h   int
	proc   *ptyrun.Process // a refused password leads to another
	unread int
	answer chan answer // set while a question is open; has room for its answer
	closed bool
}

type answer struct {
	text string
	err  error
}

func (t *terminal) send(kind byte, b []byte) error {
	return t.conn.Send(append(append(make([]byte, 0, len(b)+1), kind), b...))
}

func (t *terminal) message(m toPane) {
	if b, err := json.Marshal(m); err == nil {
		_ = t.send(frameMessage, b)
	}
}

// receive handles frames until the page closes the connection.
func (t *terminal) receive() {
	for {
		b, err := t.conn.Receive()
		if err != nil {
			return
		}
		if len(b) == 0 {
			continue
		}
		if b[0] == frameText {
			t.mu.Lock()
			if t.proc != nil {
				t.proc.Write(b[1:])
			}
			t.mu.Unlock()
			continue
		}
		var m fromPane
		if json.Unmarshal(b[1:], &m) != nil {
			continue
		}
		if m.Read > 0 {
			t.mu.Lock()
			t.unread = max(0, t.unread-m.Read)
			t.mu.Unlock()
			t.room.Broadcast()
		}
		if m.Cols > 0 && m.Rows > 0 {
			t.resize(m.Cols, m.Rows)
		}
		if m.Answer != nil {
			t.finish(answer{text: *m.Answer})
		} else if m.Cancel {
			t.finish(answer{err: tty.ErrCanceled})
		}
	}
}

func (t *terminal) resize(w, h int) {
	t.mu.Lock()
	t.w, t.h = w, h
	p := t.proc
	t.mu.Unlock()
	if p != nil {
		_ = p.Resize(w, h)
	}
}

func (t *terminal) output(b []byte) {
	t.mu.Lock()
	for t.unread > maxUnread && !t.closed {
		t.room.Wait()
	}
	t.unread += len(b)
	t.mu.Unlock()
	_ = t.send(frameText, b)
}

// Start runs cmd in the pane.
func (t *terminal) Start(cmd *exec.Cmd) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return tty.ErrCanceled
	}
	p, err := ptyrun.Start(cmd, t.w, t.h, t.output)
	if err != nil {
		return err
	}
	t.proc = p
	return nil
}

// Wait waits for cmd to end.
func (t *terminal) Wait(cmd *exec.Cmd) error {
	t.mu.Lock()
	p := t.proc
	t.mu.Unlock()
	err := p.Wait(cmd)
	t.mu.Lock()
	if t.proc == p {
		t.proc = nil
	}
	t.mu.Unlock()
	return err
}

// Ask puts a question over the pane.
func (t *terminal) Ask(prompt string, hide bool) (string, error) {
	t.mu.Lock()
	if t.closed || t.answer != nil {
		t.mu.Unlock()
		return "", tty.ErrCanceled
	}
	c := make(chan answer, 1)
	t.answer = c
	t.mu.Unlock()
	t.message(toPane{Ask: &ask{Prompt: prompt, Hide: hide}})
	a := <-c
	return a.text, a.err
}

// CancelAsk ends a question nobody will answer any more.
func (t *terminal) CancelAsk() { t.finish(answer{err: tty.ErrCanceled}) }

// Connected tells the page that the user is logged in.
func (t *terminal) Connected() { t.message(toPane{Connected: true}) }

func (t *terminal) finish(a answer) {
	t.mu.Lock()
	c := t.answer
	t.answer = nil
	t.mu.Unlock()
	if c != nil {
		// First, or it could take away the question that follows.
		t.message(toPane{AskDone: true})
		c <- a
	}
}

// Close ends whatever runs in the pane.
func (t *terminal) Close() {
	t.mu.Lock()
	t.closed = true
	p := t.proc
	t.mu.Unlock()
	t.room.Broadcast()
	t.CancelAsk()
	if p != nil {
		p.Close()
	}
}
