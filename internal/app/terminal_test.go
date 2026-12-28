package app

import (
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/keychain"
	"github.com/cheatdroit/zapssh/internal/pane"
	"github.com/cheatdroit/zapssh/internal/sshexec"
)

// typist answers questions by typing into a real pane.
type typist struct {
	*pane.Pane
	answers []string
	mu      sync.Mutex
	runs    int

	logins int    // reported
	saved  string // the password in the keychain at that time
	server inventory.Server
}

func (p *typist) Connected() {
	p.logins++
	p.saved, _ = keychain.Get(passwordKey(p.server))
}

func (p *typist) Start(cmd *exec.Cmd) error {
	p.mu.Lock()
	p.runs++
	p.mu.Unlock()
	return p.Pane.Start(cmd)
}

func (p *typist) Ask(prompt string, hide bool) (string, error) {
	if len(p.answers) > 0 {
		text := p.answers[0]
		p.answers = p.answers[1:]
		time.AfterFunc(50*time.Millisecond, func() {
			if text == "^C" {
				p.Key(uv.KeyPressEvent{Code: 'c', Mod: uv.ModCtrl})
				return
			}
			p.Paste(text)
			p.Key(uv.KeyPressEvent{Code: uv.KeyEnter})
		})
	}
	return p.Pane.Ask(prompt, hide)
}

func (p *typist) screen() string { return strings.TrimSpace(strings.Join(p.Lines(nil), "\n")) }

func (p *typist) await(want string) bool {
	for range 2000 {
		if strings.Contains(p.screen(), want) {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// typeAt types a line once the screen shows want.
func (p *typist) typeAt(want, line string) {
	if p.await(want) {
		p.Paste(line + "\n")
	}
}

// The TUI's way of connecting: ssh runs in a pane and passwords are typed there.
func TestConnectInPane(t *testing.T) {
	w := setup(t)
	w.web.Password.Store("s3cret")
	a := open(t)
	s := w.personal("nas", w.web, "")
	add(t, a, s, nil)
	connect := func(exit bool, answers ...string) (*typist, Outcome, error) {
		t.Helper()
		p := &typist{Pane: pane.New(80, 24, func() {}), answers: answers, server: s}
		defer p.Close()
		type result struct {
			out Outcome
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := open(t).Connect(t.Context(), "nas", sshexec.Options{Terminal: p})
			done <- result{out, err}
		}()
		go func() {
			p.typeAt("$", "hello")
			if exit {
				p.typeAt("ran: hello", "exit")
			} else if p.await("ran: hello") {
				p.Close()
			}
		}()
		select {
		case r := <-done:
			return p, r.out, r.err
		case <-time.After(15 * time.Second):
			t.Errorf("did not end, %d sessions on the server:\n%s", w.web.Sessions.Load(), p.screen())
			p.Close()
			r := <-done
			return p, r.out, r.err
		}
	}

	if _, _, err := connect(true, "^C"); err == nil {
		t.Error("Ctrl+C at the password did not stop the connection")
	}
	p, out, err := connect(true, "typo", "s3cret")
	if err != nil || out.Code != 3 || p.runs != 2 || !strings.Contains(p.screen(), "logout") || strings.Contains(p.screen(), "s3cret") {
		t.Errorf("code %d, %d runs, %v\n%s", out.Code, p.runs, err, p.screen())
	}
	if p.logins != 1 || p.saved != "s3cret" {
		t.Errorf("%d logins were reported, with %q saved", p.logins, p.saved)
	}
	if pw, _ := keychain.Get(passwordKey(s)); pw != "s3cret" {
		t.Errorf("saved %q", pw)
	}
	for range 8 {
		p, out, err = connect(true) // nothing to answer now
		if err != nil || out.Code != 3 || p.runs != 1 || p.logins != 1 {
			t.Errorf("code %d, %d runs, %v\n%s", out.Code, p.runs, err, p.screen())
		}
	}

	// Closing the tab must not look like a login that worked and ended.
	if _, out, _ = connect(false); out.Code != 255 {
		t.Errorf("code %d after closing the pane", out.Code)
	}
}
