package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/pane"
)

// tab is a session shown beside the server list.
type tab struct {
	name  string // the server's full name
	pane  *pane.Pane
	stop  context.CancelFunc
	done  chan struct{} // closed when the session has ended
	ended bool          // it failed or was lost, and the reason is on screen

	sel      *pane.Selection
	dragging bool
}

type (
	ended struct {
		tab *tab
		out app.Outcome
		err error
	}
	painted struct{}
)

// paintEvery limits how often output is drawn: often enough to feel instant,
// without spending the whole processor on a flood of text.
const paintEvery = 8 * time.Millisecond

// waitForPaint reports the next change in any pane.
func (m *model) waitForPaint() tea.Msg {
	select {
	case <-m.paint:
		return painted{}
	case <-m.ctx.Done():
		return nil
	}
}

func (m *model) repaintLater() tea.Msg {
	time.Sleep(paintEvery)
	return m.waitForPaint()
}

func (m *model) changed() {
	select {
	case m.paint <- struct{}{}:
	default: // one is already waiting
	}
}

// open connects to a server in a new tab.
func (m *model) open(name string) tea.Cmd {
	w, h := m.paneSize()
	t := &tab{name: name, pane: pane.New(w, h, m.changed)}
	m.tabs = append(m.tabs, t)
	m.show(len(m.tabs) - 1)
	return m.connect(t)
}

func (m *model) connect(t *tab) tea.Cmd {
	ctx, stop := context.WithCancel(m.ctx)
	done := make(chan struct{})
	t.stop, t.done, t.ended, t.sel = stop, done, false, nil
	t.pane.Print("Connecting to " + t.name + "...\n")
	var out app.Outcome
	var err error
	go func() {
		defer close(done)
		out, err = m.svc.connect(ctx, t.name, t.pane)
	}()
	return func() tea.Msg {
		<-done
		return ended{t, out, err}
	}
}

func (m *model) finished(msg ended) tea.Cmd {
	t, out := msg.tab, msg.out
	t.stop()
	canceled := errors.Is(msg.err, context.Canceled) || msg.err == nil && out.Code == 130
	i := m.index(t)
	if i >= 0 && !canceled && (msg.err != nil || out.Code == 255) {
		// Closing the tab would hide the reason.
		t.ended = true
		t.pane.Reset()
		if msg.err == nil {
			t.pane.Print("The connection to " + t.name + " failed or was lost.\n")
		} else {
			t.pane.Print("zapssh: " + msg.err.Error() + "\n")
		}
		for _, n := range out.Notes {
			t.pane.Print("zapssh: " + n + "\n")
		}
		t.pane.Print("\nPress Enter to connect again, or Esc to close this tab.\n")
	} else {
		if i >= 0 {
			m.closeTab(i)
		}
		if len(out.Notes) > 0 {
			m.say(strings.Join(out.Notes, "; "))
		}
	}
	m.reload()
	return m.refresh()
}

func (m *model) index(t *tab) int {
	for i := range m.tabs {
		if m.tabs[i] == t {
			return i
		}
	}
	return -1
}

func (m *model) current() *tab {
	if m.tab < 0 || m.tab >= len(m.tabs) {
		return nil
	}
	return m.tabs[m.tab]
}

// show brings a tab to the front and sends typing there.
func (m *model) show(i int) {
	if i >= 0 && i < len(m.tabs) {
		m.tab, m.inTab, m.message, m.confirm = i, true, "", nil
	}
}

// closeTab ends a tab's session. Typing goes back to the list rather than to
// another server, where it was not meant.
func (m *model) closeTab(i int) {
	t := m.tabs[i]
	t.stop()
	t.pane.Close()
	m.tabs = append(m.tabs[:i], m.tabs[i+1:]...)
	if i == m.tab {
		m.inTab = false
	}
	if i < m.tab || m.tab == len(m.tabs) {
		m.tab = max(0, m.tab-1)
	}
}

// askClose closes a tab, after a question if its session is still running.
func (m *model) askClose(i int) {
	if i < 0 || i >= len(m.tabs) {
		return
	}
	t := m.tabs[i]
	if t.ended {
		m.closeTab(i)
		return
	}
	m.inTab = false
	m.confirm = &confirm{
		text: "Close the open session on " + t.name + "?",
		keys: "Y close   N keep",
		yes: func() tea.Cmd {
			if i := m.index(t); i >= 0 {
				m.closeTab(i)
			}
			return nil
		},
	}
}

func (m *model) quit() tea.Cmd {
	running := 0
	for _, t := range m.tabs {
		if !t.ended {
			running++
		}
	}
	if running == 0 {
		return tea.Quit
	}
	what := "the open session"
	if running > 1 {
		what = fmt.Sprintf("%d open sessions", running)
	}
	m.inTab = false
	m.confirm = &confirm{text: "Close " + what + " and quit?", keys: "Y quit   N stay", yes: func() tea.Cmd { return tea.Quit }}
	return nil
}

// closeAll ends every session and gives each a moment to clean up.
func (m *model) closeAll() {
	for _, t := range m.tabs {
		t.stop()
		t.pane.Close()
	}
	limit := time.After(2 * time.Second)
	for _, t := range m.tabs {
		select {
		case <-t.done:
		case <-limit:
			return
		}
	}
}

// tabKey handles keys that work both in a session and in the list.
func (m *model) tabKey(k string) bool {
	if n, ok := strings.CutPrefix(k, "alt+"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 1 && i <= len(m.tabs) {
			m.show(i - 1)
			return true
		}
	}
	if k == "f12" && len(m.tabs) > 0 {
		m.inTab, m.message = !m.inTab, ""
		return true
	}
	return false
}

// sessionKey sends a key to the server. Only the keys on the bottom line are
// kept back, because the programs there need the others.
func (m *model) sessionKey(t *tab, k tea.KeyPressMsg) tea.Cmd {
	if !t.dragging {
		t.sel = nil
	}
	_, h := m.paneSize()
	switch s := k.String(); {
	case s == "shift+pgup":
		t.pane.Scroll(h - 1)
	case s == "shift+pgdown":
		t.pane.Scroll(1 - h)
	case t.ended && s == "enter":
		return m.connect(t)
	case t.ended && (s == "esc" || s == "ctrl+c" || s == "ctrl+d"):
		m.closeTab(m.index(t))
	case !t.ended:
		t.pane.Key(uv.KeyPressEvent(k))
	}
	return nil
}

const doubleClick = 500 * time.Millisecond

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	e := msg.Mouse()
	l := m.layout()
	t := m.current()
	if t != nil && t.dragging {
		return m.drag(t, msg, l)
	}
	if m.confirm != nil || m.busy {
		return nil
	}
	_, clicked := msg.(tea.MouseClickMsg)
	if l.side > 0 && e.X < l.side {
		return m.sideMouse(msg, l)
	}
	if t == nil || e.X < l.right {
		return nil
	}
	if e.Y == 0 {
		if clicked {
			for _, x := range m.tabBar(m.width - l.right) {
				if at := e.X - l.right; at >= x.from && at < x.to {
					if at >= x.to-3 || e.Button == tea.MouseMiddle {
						m.askClose(x.tab)
					} else {
						m.show(x.tab)
					}
				}
			}
		}
		return nil
	}
	if e.Y >= m.height-1 {
		return nil
	}
	if clicked {
		m.inTab, m.message = true, ""
	}
	at := uv.Mouse{X: e.X - l.right, Y: e.Y - 1, Button: e.Button, Mod: e.Mod}
	if t.pane.WantsMouse() && !t.ended {
		switch msg.(type) {
		case tea.MouseClickMsg:
			t.pane.Mouse(uv.MouseClickEvent(at))
		case tea.MouseReleaseMsg:
			t.pane.Mouse(uv.MouseReleaseEvent(at))
		case tea.MouseMotionMsg:
			t.pane.Mouse(uv.MouseMotionEvent(at))
		case tea.MouseWheelMsg:
			t.pane.Mouse(uv.MouseWheelEvent(at))
		}
		return nil
	}
	switch {
	case e.Button == tea.MouseWheelUp:
		t.pane.Wheel(3)
	case e.Button == tea.MouseWheelDown:
		t.pane.Wheel(-3)
	case clicked && e.Button == tea.MouseLeft:
		p := t.pane.At(at.X, at.Y)
		t.sel, t.dragging, m.anchor = nil, true, p
	}
	return nil
}

// drag marks text, and copies it when the button is released.
func (m *model) drag(t *tab, msg tea.MouseMsg, l layout) tea.Cmd {
	e := msg.Mouse()
	w, h := m.paneSize()
	p := t.pane.At(max(0, min(e.X-l.right, w-1)), max(0, min(e.Y-1, h-1)))
	if p != m.anchor {
		t.sel = &pane.Selection{From: m.anchor, To: p}
	}
	if _, ok := msg.(tea.MouseReleaseMsg); !ok {
		return nil
	}
	t.dragging = false
	if t.sel == nil {
		return nil
	}
	text := t.pane.Text(*t.sel)
	if text == "" {
		return nil
	}
	return tea.SetClipboard(text)
}

func (m *model) sideMouse(msg tea.MouseMsg, l layout) tea.Cmd {
	e := msg.Mouse()
	switch {
	case e.Button == tea.MouseWheelUp:
		m.move(-3)
	case e.Button == tea.MouseWheelDown:
		m.move(3)
	default:
		if _, ok := msg.(tea.MouseClickMsg); !ok || e.Button != tea.MouseLeft {
			return nil
		}
		m.inTab, m.message = false, ""
		rows, _ := m.rows()
		r := e.Y - sideTop + m.top
		if e.Y < sideTop || e.Y >= sideTop+m.listHeight() || r >= len(rows) || rows[r] < 0 {
			return nil
		}
		again := m.at == rows[r] && time.Since(m.clicked) < doubleClick
		m.at, m.clicked = rows[r], time.Now()
		if again {
			m.clicked = time.Time{}
			return m.open(m.shown[m.at].FullName())
		}
	}
	return nil
}

// hangUp is sent when the window zapssh runs in is closed.
var hangUp = []os.Signal{syscall.SIGHUP}
