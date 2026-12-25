// Package tui is the interactive screen. It only shows things and collects
// input: everything it does goes through the app package, like the commands.
package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"velosh/internal/app"
	"velosh/internal/inventory"
	"velosh/internal/vault"
)

// Run shows the TUI until the user quits.
func Run(ctx context.Context) error {
	// Ctrl+C during a session must not end the TUI's own work.
	_, err := tea.NewProgram(newModel(context.WithoutCancel(ctx), live{})).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

type screen int

const (
	onList screen = iota
	onForm
	onLogin
	onRemove
)

type model struct {
	ctx    context.Context
	svc    service
	screen screen
	width  int
	height int

	search  textinput.Model
	all     []inventory.Server
	shown   []inventory.Server
	at      int // selected position in shown
	top     int // first visible row
	status  status
	loading bool

	message string
	bad     bool

	form   *form
	target inventory.Server // being edited or removed; empty when adding
	busy   bool             // waiting for a save, login or removal
}

func newModel(ctx context.Context, svc service) *model {
	in := textinput.New()
	in.Prompt = ""
	in.SetVirtualCursor(false)
	in.Focus()
	m := &model{ctx: ctx, svc: svc, search: in, width: 80, height: 24}
	m.reload()
	if len(m.all) == 0 && !m.status.loggedIn {
		m.message = "No servers yet. Ctrl+N adds one of your own; Ctrl+L logs in to your team's Vault."
	}
	return m
}

type (
	refreshed struct {
		list app.List
		err  error
	}
	connected struct {
		name string
		out  app.Outcome
		err  error
	}
	loaded struct {
		s   inventory.Server
		err error
	}
	saved struct {
		name string // selected afterwards
		text string
		err  error
	}
	tick struct{}
)

func (m *model) Init() tea.Cmd { return tea.Batch(m.refresh(), everyMinute()) }

func everyMinute() tea.Cmd {
	return tea.Tick(time.Minute, func(time.Time) tea.Msg { return tick{} })
}

// reload shows the local copy, keeping the selection.
func (m *model) reload() {
	m.all, m.status = m.svc.copied()
	m.filter()
}

func (m *model) refresh() tea.Cmd {
	if !m.status.loggedIn || m.loading {
		return nil
	}
	m.loading = true
	return func() tea.Msg {
		l, err := m.svc.refresh(m.ctx)
		return refreshed{l, err}
	}
}

func (m *model) selected() (inventory.Server, bool) {
	if m.at < 0 || m.at >= len(m.shown) {
		return inventory.Server{}, false
	}
	return m.shown[m.at], true
}

// filter applies the search. Every word must appear somewhere in the entry.
func (m *model) filter() {
	old, had := m.selected()
	words := strings.Fields(strings.ToLower(m.search.Value()))
	m.shown = m.shown[:0]
	m.at = 0
next:
	for _, s := range m.all {
		hay := strings.ToLower(s.FullName() + " " + s.Host + " " + s.User)
		for _, w := range words {
			if !strings.Contains(hay, w) {
				continue next
			}
		}
		if had && s.FullName() == old.FullName() {
			m.at = len(m.shown)
		}
		m.shown = append(m.shown, s)
	}
}

func (m *model) choose(name string) {
	for i, s := range m.shown {
		if s.FullName() == name {
			m.at = i
		}
	}
}

func (m *model) say(text string)  { m.message, m.bad = text, false }
func (m *model) fail(text string) { m.message, m.bad = text, true }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tick:
		_, m.status = m.svc.copied()
		return m, everyMinute()
	case refreshed:
		m.loading = false
		_, m.status = m.svc.copied()
		if msg.err != nil {
			m.fail(msg.err.Error())
			return m, nil
		}
		m.all = msg.list.Servers
		m.filter()
		if len(msg.list.Warnings) > 0 {
			m.fail(errors.Join(msg.list.Warnings...).Error())
		}
		return m, nil
	case connected:
		m.reload()
		m.message = ""
		switch {
		case msg.err != nil:
			m.fail(msg.err.Error())
		case msg.out.Code == 255:
			m.fail("The connection to " + msg.name + " failed or was lost.")
		case len(msg.out.Notes) > 0:
			m.say(strings.Join(msg.out.Notes, "; "))
		}
		return m, m.refresh()
	case loaded:
		m.busy = false
		if msg.err != nil {
			m.fail(msg.err.Error())
			return m, nil
		}
		m.message = ""
		m.target, m.form, m.screen = msg.s, serverForm(msg.s, true), onForm
		return m, nil
	case saved:
		m.busy = false
		if msg.err != nil {
			if m.form != nil {
				m.form.err = msg.err.Error()
			} else {
				m.fail(msg.err.Error())
			}
			return m, nil
		}
		m.form, m.screen = nil, onList
		m.search.Reset()
		m.reload()
		m.choose(msg.name)
		m.say(msg.text)
		m.loading = false
		return m, m.refresh()
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.busy {
			return m, nil
		}
		switch m.screen {
		case onForm, onLogin:
			return m, m.formKey(msg)
		case onRemove:
			return m, m.removeKey(msg)
		}
		return m, m.listKey(msg)
	}
	// Pasted text and similar go to whatever is being typed in.
	if m.busy {
		return m, nil
	}
	if m.form != nil {
		_, cmd := m.form.update(msg)
		m.form.settle()
		return m, cmd
	}
	return m, m.typed(msg)
}

func (m *model) typed(msg tea.Msg) tea.Cmd {
	before := m.search.Value()
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	if m.search.Value() != before {
		m.filter()
		m.at, m.top = 0, 0 // the best match for a new search is the first
	}
	return cmd
}

func (m *model) listKey(k tea.KeyPressMsg) tea.Cmd {
	page := max(1, m.listHeight()-1)
	move := func(by int) { m.at = max(0, min(m.at+by, len(m.shown)-1)) }
	switch k.String() {
	case "up":
		move(-1)
	case "down":
		move(1)
	case "pgup":
		move(-page)
	case "pgdown":
		move(page)
	case "esc":
		if m.search.Value() == "" {
			return tea.Quit
		}
		m.search.Reset()
		m.filter()
	case "enter":
		if s, ok := m.selected(); ok {
			c := &session{m: m, name: s.FullName()}
			return tea.Exec(c, func(err error) tea.Msg { return connected{s.FullName(), c.out, err} })
		}
	case "ctrl+n":
		m.message = ""
		m.target = inventory.Server{}
		m.form, m.screen = serverForm(inventory.Server{}, false), onForm
	case "ctrl+e":
		if s, ok := m.selected(); ok {
			m.busy = true
			m.say("Loading " + s.FullName() + "...")
			return func() tea.Msg {
				cur, err := m.svc.get(m.ctx, s.FullName())
				return loaded{cur, err}
			}
		}
	case "ctrl+d":
		if s, ok := m.selected(); ok {
			m.message = ""
			m.target, m.screen = s, onRemove
		}
	case "ctrl+l":
		m.message = ""
		m.form, m.screen = loginForm(m.svc.settings()), onLogin
	case "ctrl+r":
		m.message = ""
		if !m.status.loggedIn {
			m.reload()
		}
		return m.refresh()
	default:
		return m.typed(k)
	}
	return nil
}

func (m *model) removeKey(k tea.KeyPressMsg) tea.Cmd {
	s := m.target
	switch k.String() {
	case "y", "Y":
		m.busy = true
		m.screen = onList
		m.say("Removing " + s.FullName() + "...")
		return func() tea.Msg {
			return saved{"", "Removed " + s.FullName() + ".", m.svc.remove(m.ctx, s)}
		}
	case "n", "N", "esc", "enter":
		m.screen = onList
	}
	return nil
}

func (m *model) formKey(k tea.KeyPressMsg) tea.Cmd {
	if k.String() == "esc" {
		m.form, m.screen = nil, onList
		return nil
	}
	submit, cmd := m.form.update(k)
	m.form.settle()
	if !submit {
		return cmd
	}
	m.form.err = ""
	m.busy = true
	if m.screen == onLogin {
		return m.submitLogin()
	}
	return m.submitServer()
}

func (m *model) submitLogin() tea.Cmd {
	address, user, password := m.form.get("address"), m.form.get("user"), m.form.get("password")
	return func() tea.Msg {
		if address == "" || user == "" || password == "" {
			return saved{err: errors.New("fill in all three fields")}
		}
		return saved{"", "Logged in as " + user + ".", m.svc.login(m.ctx, address, user, password)}
	}
}

func (m *model) submitServer() tea.Cmd {
	f, editing := m.form, m.target.Name != ""
	s := m.target
	if !editing {
		s.Name, s.Env = f.get("name"), f.get("env")
	}
	oldAuth := s.Auth
	f.server(&s)
	password, importKey, phrase := f.get("password"), f.get("import"), f.get("passphrase")
	return func() tea.Msg {
		if !inventory.ValidName(s.Name) {
			return saved{err: errors.New("the name may use letters, digits, dots, dashes and underscores, and must start with a letter or digit")}
		}
		if !inventory.ValidName(s.Env) {
			return saved{err: errors.New("the environment name may use letters, digits, dots, dashes and underscores")}
		}
		if s.Host == "" || s.User == "" {
			return saved{err: errors.New("host and user are needed")}
		}
		var err error
		if s.KeyFile, err = app.KeyFilePath(s.KeyFile); err != nil {
			return saved{err: err}
		}
		cred, err := credential(s, password, importKey, phrase, !editing || s.Auth != oldAuth)
		if err != nil {
			return saved{err: err}
		}
		if !editing {
			return saved{s.FullName(), "Added " + s.FullName() + ".", m.svc.add(m.ctx, s, cred)}
		}
		err = m.svc.edit(m.ctx, s.Env, s.Name, cred, func(cur *inventory.Server) {
			key := s.KeyFile
			f.server(cur)
			cur.KeyFile = key
		})
		return saved{s.FullName(), "Changed " + s.FullName() + ".", err}
	}
}

// credential builds what a login method stores in Vault; nil means nothing
// changes there.
func credential(s inventory.Server, password, importKey, phrase string, needed bool) (*vault.Credential, error) {
	switch s.Auth {
	case inventory.AuthVaultPassword:
		if password != "" {
			return &vault.Credential{Password: password}, nil
		}
		if needed {
			return nil, errors.New("enter the server's password")
		}
	case inventory.AuthVaultKey:
		if importKey != "" {
			return app.KeyCredential(importKey, func() (string, error) { return phrase, nil })
		}
		if needed {
			return nil, errors.New("enter the path of the private key file")
		}
	}
	return nil, nil
}

// session is the time the terminal belongs to ssh.
type session struct {
	m    *model
	name string
	out  app.Outcome
}

func (s *session) Run() (err error) {
	s.out, err = s.m.svc.connect(s.m.ctx, s.name)
	return err
}

// ssh needs the real terminal, so what Bubble Tea offers is not used.
func (s *session) SetStdin(io.Reader)  {}
func (s *session) SetStdout(io.Writer) {}
func (s *session) SetStderr(io.Writer) {}

func (s status) String() string {
	switch {
	case !s.used:
		return "personal servers only"
	case !s.loggedIn:
		return "not logged in: Ctrl+L"
	case s.expires.IsZero():
		return s.user
	}
	d := max(0, time.Until(s.expires)).Round(time.Minute)
	return fmt.Sprintf("%s · Vault · %dh %02dm left", s.user, int(d.Hours()), int(d.Minutes())%60)
}
