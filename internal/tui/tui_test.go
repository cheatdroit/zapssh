package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/vault"
)

type fake struct {
	list    []inventory.Server
	st      app.Status
	err     error
	added   []inventory.Server
	cred    *vault.Credential
	edited  inventory.Server
	removed []string
	logins  []string
}

func (f *fake) Copied() ([]inventory.Server, app.Status) { return f.list, f.st }
func (f *fake) Refresh(context.Context) (app.List, error) {
	return app.List{Servers: f.list}, f.err
}
func (f *fake) Connect(context.Context, string, sshexec.Terminal) (app.Outcome, error) {
	return app.Outcome{}, nil
}
func (f *fake) Get(_ context.Context, name string) (inventory.Server, error) {
	for _, s := range f.list {
		if s.FullName() == name {
			return s, f.err
		}
	}
	return inventory.Server{}, errors.New("gone")
}
func (f *fake) Add(_ context.Context, s inventory.Server, c *vault.Credential) error {
	f.added, f.cred = append(f.added, s), c
	return f.err
}
func (f *fake) Edit(_ context.Context, env, name string, c *vault.Credential, update func(*inventory.Server)) error {
	s, _ := f.Get(context.Background(), env+"/"+name)
	update(&s)
	f.edited, f.cred = s, c
	return f.err
}
func (f *fake) Remove(_ context.Context, s inventory.Server) error {
	f.removed = append(f.removed, s.FullName())
	return f.err
}
func (f *fake) Login(_ context.Context, a, u, p string) error {
	f.logins = append(f.logins, a+" "+u+" "+p)
	return f.err
}
func (f *fake) Settings() (string, string) { return "https://vault:8200", "asha" }

func sample() *fake {
	return &fake{
		st: app.Status{Used: true, LoggedIn: true, User: "asha", Expires: time.Now().Add(8 * time.Hour)},
		list: []inventory.Server{
			{Env: "personal", Name: "nas", Host: "192.168.1.20", Port: 22, User: "admin", Auth: "password"},
			{Env: "production", Name: "api-01", Host: "10.0.0.5", Port: 22, User: "deploy", Auth: "certificate", Principal: "production", Role: "prod", Bastion: "gateway"},
			{Env: "production", Name: "gateway", Host: "203.0.113.9", Port: 22, User: "deploy", Auth: "certificate", Principal: "bastion", HostKey: "ssh-ed25519 AAAA"},
			{Env: "uat", Name: "api-01", Host: "10.1.0.5", Port: 2222, User: "deploy", Auth: "vault-password"},
		},
	}
}

// do sends a message and then whatever it leads to, except timers and ssh.
func do(m *model, msg tea.Msg) {
	_, cmd := m.Update(msg)
	if cmd == nil {
		return
	}
	switch r := cmd().(type) {
	case refreshed, saved, loaded:
		do(m, r)
	}
}

func press(m *model, keys ...string) {
	special := map[string]rune{"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "f12": tea.KeyF12, "left": tea.KeyLeft, "right": tea.KeyRight, "pgdown": tea.KeyPgDown}
	for _, k := range keys {
		if c, ok := special[k]; ok {
			do(m, tea.KeyPressMsg{Code: c})
		} else if rest, ok := strings.CutPrefix(k, "ctrl+"); ok {
			do(m, tea.KeyPressMsg{Code: rune(rest[0]), Mod: tea.ModCtrl})
		} else {
			for _, r := range k {
				do(m, tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

func shot(m *model) string { return ansi.Strip(m.View().Content) }

func names(m *model) string {
	var n []string
	for _, s := range m.shown {
		n = append(n, s.FullName())
	}
	return strings.Join(n, " ")
}

func TestSearch(t *testing.T) {
	m := newModel(t.Context(), sample())
	press(m, "api prod")
	if names(m) != "production/api-01" {
		t.Errorf("shown: %s", names(m))
	}
	press(m, "backspace", "backspace", "backspace", "backspace", "backspace")
	if names(m) != "production/api-01 uat/api-01" || m.search.Value() != "api" {
		t.Errorf("after Backspace: %q, %s", m.search.Value(), names(m))
	}
	// Letters that are shortcuts in other programs are just text here.
	press(m, "esc", "q")
	if m.search.Value() != "q" || !strings.Contains(shot(m), "No server matches") {
		t.Errorf("typing q:\n%s", shot(m))
	}
}

// The complaint that started this: Backspace while editing must only delete.
func TestBackspaceStaysInTheField(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "nas", "ctrl+e")
	if m.screen != onForm || m.form.current().id != "host" {
		t.Fatalf("not editing the host:\n%s", shot(m))
	}
	for range 30 { // more than there is to delete
		press(m, "ctrl+h") // what some terminals send for Backspace
		press(m, "backspace")
	}
	if m.form.current().id != "host" || m.form.get("host") != "" || m.form.get("user") != "admin" {
		t.Fatalf("Backspace left the field:\n%s", shot(m))
	}
	press(m, "nas.lan", "left", "left", "left", "backspace", "x")
	if m.form.get("host") != "nasxlan" || m.form.current().id != "host" {
		t.Errorf("host %q", m.form.get("host"))
	}
	press(m, "ctrl+s")
	if f.edited.Host != "nasxlan" || f.edited.Name != "nas" || m.screen != onList {
		t.Errorf("saved %+v", f.edited)
	}
}

func TestEditKeepsHiddenFields(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "prod api", "ctrl+e", "tab", "backspace", "ctrl+s")
	if f.edited.User != "deplo" || f.edited.Role != "prod" || f.edited.Principal != "production" || f.edited.Bastion != "gateway" || f.cred != nil {
		t.Errorf("%+v %v", f.edited, f.cred)
	}
	if s, _ := m.selected(); s.FullName() != "production/api-01" {
		t.Errorf("selection lost: %s", s.FullName())
	}
}

func TestAdd(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "ctrl+n", "box", "tab", "10.0.0.8", "tab", "root", "ctrl+s")
	if len(f.added) != 1 || f.added[0].Env != "personal" || f.added[0].Auth != "password" || f.added[0].Port != 0 {
		t.Fatalf("%+v", f.added)
	}
	// A shared server whose password goes to Vault.
	press(m, "ctrl+n", "old", "tab", "h", "tab", "root", "tab", "2200", "tab")
	for range len("personal") {
		press(m, "backspace")
	}
	press(m, "uat", "tab")
	if m.form.get("login") != "certificate" {
		t.Fatalf("login for a shared server: %s", m.form.get("login"))
	}
	press(m, "right", "tab", "s3cret q")
	if s := shot(m); strings.Contains(s, "s3cret") || !strings.Contains(s, "********") {
		t.Errorf("the password is visible:\n%s", s)
	}
	press(m, "ctrl+s")
	if len(f.added) != 2 || f.added[1].FullName() != "uat/old" || f.added[1].Port != 2200 || f.cred == nil || f.cred.Password != "s3cret q" {
		t.Errorf("%+v %+v", f.added, f.cred)
	}
}

func TestFormErrorsKeepInput(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "ctrl+n", "bad name", "ctrl+s")
	if len(f.added) != 0 || !strings.Contains(shot(m), "not a valid server name") || m.form.get("name") != "bad name" {
		t.Errorf("%s", shot(m))
	}
	f.err = errors.New("someone else changed it")
	press(m, "esc", "nas", "ctrl+e", "x", "ctrl+s")
	if m.screen == onForm {
		t.Error("get failed but the form opened")
	}
	press(m, "esc", "ctrl+l", "pw", "ctrl+s")
	if m.screen != onLogin || !strings.Contains(shot(m), "someone else changed it") {
		t.Errorf("%s", shot(m))
	}
}

func TestRemoveNeedsYes(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "uat", "ctrl+d")
	if m.confirm == nil || m.confirm.text != "Remove uat/api-01 for everyone who uses it?" || !strings.Contains(shot(m), "Remove uat/api-01 for") {
		t.Errorf("%s", shot(m))
	}
	press(m, "enter")
	if len(f.removed) != 0 || m.screen != onList {
		t.Error("Enter removed a server")
	}
	press(m, "ctrl+d", "y")
	if len(f.removed) != 1 || f.removed[0] != "uat/api-01" {
		t.Errorf("%v", f.removed)
	}
}

func TestLogin(t *testing.T) {
	f := &fake{st: app.Status{Used: true}}
	m := newModel(t.Context(), f)
	press(m, "ctrl+l")
	if m.form.current().id != "password" {
		t.Errorf("starts at %s", m.form.current().id)
	}
	press(m, " pw ", "enter")
	if len(f.logins) != 1 || f.logins[0] != "https://vault:8200 asha  pw " {
		t.Errorf("%q", f.logins)
	}
}

func TestSelectionSurvivesRefresh(t *testing.T) {
	f := sample()
	m := newModel(t.Context(), f)
	press(m, "down", "down")
	want, _ := m.selected()
	list := append([]inventory.Server{{Env: "dev", Name: "a", Host: "h", User: "u"}}, f.list...)
	do(m, refreshed{list: app.List{Servers: list}})
	if got, _ := m.selected(); got.FullName() != want.FullName() {
		t.Errorf("moved from %s to %s", want.FullName(), got.FullName())
	}
}

func TestFitsEveryWindow(t *testing.T) {
	f := sample()
	for i := range 200 {
		f.list = append(f.list, inventory.Server{Env: "zone", Name: fmt.Sprintf("n-%03d", i), Host: "h\x1b[2Jx", User: "u", Auth: "agent"})
	}
	m := newModel(t.Context(), f)
	m.fail(strings.Repeat("a long message ", 20))
	for _, screen := range []string{"", "ctrl+n"} {
		press(m, "esc")
		if screen != "" {
			press(m, screen)
		}
		for w := 1; w < 130; w += 7 {
			for h := 1; h < 40; h += 3 {
				do(m, tea.WindowSizeMsg{Width: w, Height: h})
				if screen == "" {
					press(m, "pgdown")
				}
				lines := strings.Split(m.View().Content, "\n")
				if len(lines) > h {
					t.Fatalf("%dx%d: %d lines", w, h, len(lines))
				}
				for _, l := range lines {
					if ansi.StringWidth(l) > w || strings.Contains(l, "\x1b[2J") {
						t.Fatalf("%dx%d: bad line %q", w, h, l)
					}
				}
				if s, _ := m.selected(); screen == "" && h > 7 && w > 20 && !strings.Contains(shot(m), ">") {
					t.Fatalf("%dx%d: %s is not visible\n%s", w, h, s.FullName(), shot(m))
				}
			}
		}
	}
}

func TestSearchIsFast(t *testing.T) {
	r := testing.Benchmark(BenchmarkKeystroke1000)
	if d := time.Duration(r.NsPerOp()); d > 16*time.Millisecond {
		t.Errorf("two key presses among 1,000 servers took %v", d)
	}
}

func BenchmarkKeystroke1000(b *testing.B) {
	f := sample()
	for i := range 1000 {
		f.list = append(f.list, inventory.Server{Env: "zone", Name: fmt.Sprintf("n-%03d", i), Host: "10.0.0.1", User: "deploy", Auth: "certificate"})
	}
	m := newModel(b.Context(), f)
	for b.Loop() {
		press(m, "n", "backspace")
		_ = m.View()
	}
}
