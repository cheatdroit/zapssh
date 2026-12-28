package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/monitor"
	"github.com/cheatdroit/zapssh/internal/sshexec"
)

// The test binary doubles as the program that runs in a terminal.
func TestMain(m *testing.M) {
	switch os.Getenv("DESKTOP_TEST") {
	case "":
		os.Exit(m.Run())
	case "flood":
		line := strings.Repeat("x", 99) + "\n"
		for range 40_000 { // 4 MB
			os.Stdout.WriteString(line)
		}
	case "wait":
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	os.Exit(0)
}

// page plays the window's side of a connection.
type page struct {
	t        *testing.T
	in, out  chan []byte
	closed   chan struct{}
	finished chan struct{}
}

func (p *page) Send(b []byte) error {
	select {
	case p.out <- b:
		return nil
	case <-p.closed:
		return io.ErrClosedPipe
	}
}

func (p *page) Receive() ([]byte, error) {
	select {
	case b := <-p.in:
		return b, nil
	case <-p.closed:
		return nil, io.EOF
	}
}

func (p *page) Close() error { return nil }

func (p *page) tell(m fromPane) {
	b, _ := json.Marshal(m)
	p.in <- append([]byte{frameMessage}, b...)
}

func (p *page) next() (text []byte, m toPane) {
	p.t.Helper()
	select {
	case b := <-p.out:
		if b[0] == frameText {
			return b[1:], m
		}
		if err := json.Unmarshal(b[1:], &m); err != nil {
			p.t.Fatal(err)
		}
		return nil, m
	case <-time.After(10 * time.Second):
		p.t.Fatal("nothing arrived")
		return nil, m
	}
}

// message skips output.
func (p *page) message() toPane {
	p.t.Helper()
	for {
		if text, m := p.next(); text == nil {
			return m
		}
	}
}

func (p *page) ended() {
	p.t.Helper()
	select {
	case <-p.finished:
	case <-time.After(10 * time.Second):
		p.t.Fatal("the session did not end")
	}
}

type connect func(context.Context, string, sshexec.Terminal) (app.Outcome, error)

func serve(t *testing.T, c connect) (*Sessions, *page) {
	s := NewSessions()
	s.connect = c
	p := &page{t: t, in: make(chan []byte, 100), out: make(chan []byte), closed: make(chan struct{}), finished: make(chan struct{})}
	go func() { s.Serve(p); close(p.finished) }()
	p.tell(fromPane{Open: "personal/nas", Cols: 80, Rows: 24})
	return s, p
}

func program(kind string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "DESKTOP_TEST="+kind)
	return cmd
}

func run(kind string) connect {
	return func(_ context.Context, _ string, t sshexec.Terminal) (app.Outcome, error) {
		cmd := program(kind)
		if err := t.Start(cmd); err != nil {
			return app.Outcome{}, err
		}
		return app.Outcome{}, t.Wait(cmd)
	}
}

func TestQuestions(t *testing.T) {
	_, p := serve(t, func(_ context.Context, name string, term sshexec.Terminal) (app.Outcome, error) {
		pw, err := term.Ask("Password for "+name, true)
		if err != nil || pw != "s3cret" {
			return app.Outcome{}, fmt.Errorf("got %q, %v", pw, err)
		}
		if _, err = term.Ask("Again", true); !errors.Is(err, context.Canceled) {
			return app.Outcome{}, fmt.Errorf("not canceled: %v", err)
		}
		return app.Outcome{Code: 255, Notes: []string{"password saved. To delete it: zapssh forget nas"}}, nil
	})
	if m := p.message(); m.Ask == nil || m.Ask.Prompt != "Password for personal/nas" || !m.Ask.Hide {
		t.Fatalf("%+v", m)
	}
	pw := "s3cret"
	p.tell(fromPane{Answer: &pw})
	if m := p.message(); !m.AskDone {
		t.Fatalf("%+v", m)
	}
	p.message()
	p.tell(fromPane{Cancel: true})
	p.message()
	m := p.message()
	if m.Ended == nil || !m.Ended.Failed || m.Ended.Error != "" || len(m.Ended.Notes) != 1 || m.Ended.Notes[0] != "password saved" {
		t.Errorf("%+v", m.Ended)
	}
	p.ended()
}

func TestOutputWaitsForThePage(t *testing.T) {
	_, p := serve(t, run("flood"))
	got, quiet := 0, false
	for !quiet { // the page shows nothing, so output must stop
		select {
		case b := <-p.out:
			got += len(b) - 1
		case <-time.After(500 * time.Millisecond):
			quiet = true
		}
	}
	if got < maxUnread || got > maxUnread+64*1024 {
		t.Errorf("%d bytes were sent unread", got)
	}
	p.tell(fromPane{Read: got})
	for {
		text, m := p.next()
		if m.Ended != nil {
			break
		}
		got += len(text)
		p.tell(fromPane{Read: len(text)})
	}
	if got < 4_000_000 {
		t.Errorf("only %d bytes arrived", got)
	}
	p.ended()
}

func TestClosing(t *testing.T) {
	ready := func(p *page) {
		var seen []byte
		for !bytes.Contains(seen, []byte("ready")) {
			text, _ := p.next()
			seen = append(seen, text...)
		}
	}
	_, p := serve(t, run("wait"))
	ready(p)
	close(p.closed) // the tab
	p.ended()

	s, p := serve(t, run("wait"))
	ready(p)
	if s.Open() != 1 {
		t.Errorf("%d sessions open", s.Open())
	}
	go func() { // the page is still there when the program quits
		for {
			select {
			case <-p.out:
			case <-p.finished:
				return
			}
		}
	}()
	start := time.Now()
	s.Close()
	if d := time.Since(start); d > 1900*time.Millisecond || s.Open() != 0 {
		t.Errorf("closing took %s, %d still open", d, s.Open())
	}
}

func TestPersonalServers(t *testing.T) {
	keyring.MockInit()
	t.Setenv("ZAPSSH_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("VAULT_ADDR", "")
	t.Setenv("VAULT_TOKEN", "")
	b := New("test", nil)
	ctx := t.Context()
	e := Entry{Server: Server{Env: "personal", Name: "nas", Host: "192.0.2.1", User: "admin", Auth: inventory.AuthPassword}}
	id, err := b.Save(ctx, e)
	if err != nil || id != "personal/nas" {
		t.Fatal(id, err)
	}
	if _, err := b.Save(ctx, e); err == nil || strings.Contains(err.Error(), "zapssh") {
		t.Errorf("added twice: %v", err)
	}
	e.ID, e.Port, e.User = id, 2222, "root"
	if _, err := b.Save(ctx, e); err != nil {
		t.Fatal(err)
	}
	st := b.State()
	if len(st.Servers) != 1 || st.Servers[0].Port != 2222 || st.Servers[0].User != "root" || st.Vault.SignedIn {
		t.Errorf("%+v", st)
	}
	if l, err := b.Refresh(ctx); err != nil || len(l.Servers) != 1 || len(l.Warnings) != 0 {
		t.Errorf("%+v, %v", l, err)
	}
	if err := b.Remove(ctx, id); err != nil || len(b.State().Servers) != 0 {
		t.Errorf("not removed: %v", err)
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		app.ErrNotLoggedIn.Error():             "you are not logged in",
		"x already exists; use: zapssh edit x": "x already exists",
		"no such server: x; see: zapssh list":  "no such server: x",
		"no servers yet; add your own with: zapssh add, or use your team's: zapssh login": "no servers yet",
		"host and user are needed": "host and user are needed",
	} {
		if got := plain(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestMonitor(t *testing.T) {
	m := NewMonitors()
	stopped := make(chan struct{}, 2)
	m.watch = func(ctx context.Context, name string, show func(monitor.Stats)) error {
		show(monitor.Stats{Host: name})
		<-ctx.Done()
		stopped <- struct{}{}
		return ctx.Err()
	}
	open := func() *page {
		p := &page{t: t, in: make(chan []byte, 1), out: make(chan []byte, 10), closed: make(chan struct{}), finished: make(chan struct{})}
		go func() { m.Serve(p); close(p.finished) }()
		p.in <- []byte("uat/web")
		if b := <-p.out; !bytes.Contains(b, []byte(`"host":"uat/web"`)) {
			t.Errorf("%s", b)
		}
		return p
	}
	p := open()
	close(p.closed) // the last pane of the server
	p.ended()
	<-stopped
	p = open()
	m.Close() // the program ends
	p.ended()
	<-stopped
}
