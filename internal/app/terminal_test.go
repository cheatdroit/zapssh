package app

import (
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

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

// The TUI's way of connecting: ssh runs in a pane and passwords are typed there.
func TestConnectInPane(t *testing.T) {
	w := setup(t)
	w.web.password.Store("s3cret")
	a := open(t)
	s := w.personal("nas", w.web, "")
	add(t, a, s, nil)
	connect := func(answers ...string) (*typist, Outcome, error) {
		p := &typist{Pane: pane.New(80, 24, func() {}), answers: answers}
		defer p.Close()
		out, err := open(t).Connect(t.Context(), "nas", sshexec.Options{Command: []string{"exit", "3"}, Terminal: p})
		return p, out, err
	}
	screen := func(p *typist) string { return strings.Join(p.Lines(nil), "\n") }

	if _, _, err := connect("^C"); err == nil {
		t.Error("Ctrl+C at the password did not stop the connection")
	}
	p, out, err := connect("typo", "s3cret")
	if err != nil || out.Code != 3 || p.runs != 2 || !strings.Contains(screen(p), "ran: exit 3") || strings.Contains(screen(p), "s3cret") {
		t.Errorf("code %d, %d runs, %v\n%s", out.Code, p.runs, err, screen(p))
	}
	if pw, _ := keychain.Get(passwordKey(s)); pw != "s3cret" {
		t.Errorf("saved %q", pw)
	}
	p, out, err = connect() // nothing to answer now
	if err != nil || out.Code != 3 || p.runs != 1 {
		t.Errorf("code %d, %d runs, %v\n%s", out.Code, p.runs, err, screen(p))
	}
}
