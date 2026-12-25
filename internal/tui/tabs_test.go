package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/pane"
	"github.com/cheatdroit/zapssh/internal/sshexec"
)

// sessions stands in for servers: each session waits for one line of typing.
type sessions struct {
	*fake
	names chan string
	lines chan string
	out   app.Outcome
}

func (f *sessions) connect(_ context.Context, name string, t sshexec.Terminal) (app.Outcome, error) {
	f.names <- name
	line, err := t.Ask("$ ", false)
	if err != nil {
		return app.Outcome{}, err
	}
	f.lines <- line
	return f.out, nil
}

func startSessions(t *testing.T) (*sessions, *model) {
	f := &sessions{fake: sample(), names: make(chan string, 10), lines: make(chan string, 10)}
	m := newModel(t.Context(), f)
	do(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	t.Cleanup(m.closeAll)
	return f, m
}

// ready waits until the newest session accepts typing.
func ready(t *testing.T, f *sessions, m *model, want string) {
	t.Helper()
	if got := <-f.names; got != want {
		t.Fatalf("connected to %s, want %s", got, want)
	}
	wait(t, m, "$")
}

func wait(t *testing.T, m *model, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if strings.Contains(shot(m), want) {
			return
		}
	}
	t.Fatalf("no %q in\n%s", want, shot(m))
}

// enter opens the selected server and returns what reports the session's end.
func enter(m *model) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func click(m *model, x, y int) tea.Cmd {
	_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return cmd
}

func TestTabs(t *testing.T) {
	f, m := startSessions(t)
	press(m, "nas")
	first := enter(m)
	ready(t, f, m, "personal/nas")
	// Letters, Esc and list shortcuts now belong to the server.
	press(m, "q uat")
	wait(t, m, "$ q uat")
	if m.search.Value() != "nas" || !strings.Contains(shot(m), "● nas") || !strings.Contains(shot(m), " 1 nas") {
		t.Fatalf("the list is not beside the session:\n%s", shot(m))
	}

	press(m, "f12", "esc", "uat")
	second := enter(m)
	ready(t, f, m, "uat/api-01")
	press(m, "two")
	do(m, tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	wait(t, m, "$ q uat")
	press(m, "enter")
	if l := <-f.lines; l != "q uat" {
		t.Errorf("first session got %q", l)
	}
	m.Update(first())
	// Typing must not continue on another server.
	if len(m.tabs) != 1 || m.inTab {
		t.Fatalf("%d tabs, typing in a session: %v", len(m.tabs), m.inTab)
	}
	press(m, "f12")
	press(m, "!", "enter")
	if l := <-f.lines; l != "two!" {
		t.Errorf("second session got %q", l)
	}
	m.Update(second())
	if len(m.tabs) != 0 || !strings.Contains(shot(m), "double-click to connect") {
		t.Errorf("%s", shot(m))
	}
}

func TestFailedSessionStaysAndReconnects(t *testing.T) {
	f, m := startSessions(t)
	f.out = app.Outcome{Code: 255, Notes: []string{"a hint"}}
	end := enter(m)
	ready(t, f, m, "personal/nas")
	press(m, "enter")
	m.Update(end())
	s := shot(m)
	if len(m.tabs) != 1 || !strings.Contains(s, "failed or was lost") || !strings.Contains(s, "a hint") || !strings.Contains(s, "1 nas!") {
		t.Fatalf("%s", s)
	}
	f.out = app.Outcome{}
	end = enter(m)
	<-f.names
	for m.tabs[0].ended {
		t.Fatal("not reconnected")
	}
	press(m, "f12", "ctrl+w")
	if m.confirm == nil || len(m.tabs) != 1 {
		t.Fatal("closed an open session without asking")
	}
	press(m, "enter")
	press(m, "esc") // quits, but not with a session open
	if m.confirm == nil || !strings.Contains(m.confirm.text, "quit") {
		t.Fatal("quit without asking")
	}
	press(m, "n", "ctrl+w", "y")
	if len(m.tabs) != 0 {
		t.Error("still open")
	}
	m.Update(end())
}

func TestMouse(t *testing.T) {
	f, m := startSessions(t)
	_ = m.View()
	row := func(name string) int {
		for y, l := range strings.Split(shot(m), "\n") {
			if strings.Contains(l[:min(len(l), 20)], name) {
				return y
			}
		}
		t.Fatalf("no %s in\n%s", name, shot(m))
		return 0
	}
	y := row("gateway")
	if click(m, 5, y) != nil {
		t.Error("one click connected")
	}
	if s, _ := m.selected(); s.Name != "gateway" {
		t.Errorf("selected %s", s.Name)
	}
	if click(m, 5, y) == nil {
		t.Fatal("a double click did not connect")
	}
	ready(t, f, m, "production/gateway")
	click(m, 5, row("nas"))
	if m.inTab {
		t.Error("typing should go to the list after a click there")
	}
	l := m.layout()
	click(m, l.right+5, 10)
	if !m.inTab {
		t.Error("a click in the session did not go there")
	}
	// Mark "Connecting" by dragging, even past the edges.
	m.Update(tea.MouseClickMsg{X: l.right + 9, Y: 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if !strings.Contains(m.View().Content, "\x1b[0;7mConnecting") {
		t.Errorf("nothing is marked: %q", m.View().Content)
	}
	if _, cmd := m.Update(tea.MouseReleaseMsg{X: 0, Y: 0, Button: tea.MouseLeft}); cmd == nil {
		t.Error("nothing was copied")
	}
	// The cross on the tab asks first.
	bar := m.tabBar(m.width - l.right)
	click(m, l.right+bar[0].to-2, 0)
	if m.confirm == nil {
		t.Error("the cross did nothing")
	}
}

func TestTabsFitEveryWindow(t *testing.T) {
	f, m := startSessions(t)
	for range 12 {
		enter(m)
		<-f.names
		press(m, "f12", "down")
	}
	m.tabs[3].pane.Print(strings.Repeat("wide 漢字 ", 100))
	for _, inTab := range []bool{false, true} {
		for i := range m.tabs {
			for w := 1; w < 130; w += 9 {
				for h := 1; h < 40; h += 5 {
					do(m, tea.WindowSizeMsg{Width: w, Height: h})
					m.show(i)
					m.inTab = inTab
					m.tabs[i].sel = &pane.Selection{To: pane.Point{X: w, Y: h}}
					lines := strings.Split(m.View().Content, "\n")
					if len(lines) > h {
						t.Fatalf("%dx%d: %d lines", w, h, len(lines))
					}
					for _, l := range lines {
						if ansi.StringWidth(l) > w {
							t.Fatalf("%dx%d: %d columns in %q", w, h, ansi.StringWidth(l), l)
						}
					}
				}
			}
		}
	}
}
