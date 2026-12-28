package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/cheatdroit/zapssh/internal/pane"
)

// Only the terminal's own 16 colours are used, so it follows the user's theme.
var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan)
	envStyle   = lipgloss.NewStyle().Bold(true)
	dimStyle   = lipgloss.NewStyle().Faint(true)
	pickStyle  = lipgloss.NewStyle().Reverse(true)
	badStyle   = lipgloss.NewStyle().Foreground(lipgloss.Red)
	goodStyle  = lipgloss.NewStyle().Foreground(lipgloss.Green)
)

// layout is how the width is shared out. Either part may be missing.
type layout struct {
	side  int // columns for the list
	right int // where the session begins
}

// narrow windows show the list or a session, not both.
func (m *model) narrow() bool { return m.width < 70 }

func (m *model) sideWidth() int { return max(24, min(m.width/4, 36)) }

func (m *model) layout() layout {
	switch side := m.sideWidth(); {
	case m.narrow() && !m.inTab:
		return layout{m.width, m.width}
	case m.inTab && (m.narrow() || m.hidden):
		return layout{0, 0}
	default:
		return layout{side, side + 1}
	}
}

// paneSize does not depend on where typing goes, so moving to the list and
// back does not disturb the programs on the server.
func (m *model) paneSize() (w, h int) {
	w = m.width
	if !m.narrow() && !m.hidden {
		w -= m.sideWidth() + 1
	}
	return max(1, w), max(1, m.height-2)
}

func (m *model) fit() {
	w, h := m.paneSize()
	for _, t := range m.tabs {
		t.pane.Resize(w, h)
	}
}

func (m *model) View() tea.View {
	var lines []string
	var cursor *tea.Cursor
	if m.form != nil {
		lines, cursor = m.formView()
	} else {
		lines, cursor = m.mainView()
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "zapssh"
	if t := m.current(); m.inTab && t != nil {
		v.WindowTitle = clean(t.name) + " - zapssh"
	}
	if cursor != nil && cursor.X < m.width && cursor.Y < len(lines) {
		v.Cursor = cursor
	}
	return v
}

// mainView puts the list and the session side by side, over a line of keys.
func (m *model) mainView() ([]string, *tea.Cursor) {
	l := m.layout()
	h := max(0, m.height-1)
	var side, right []string
	var cursor, sideCursor *tea.Cursor
	if l.side > 0 {
		side, sideCursor = m.sideView(l.side)
	}
	if width := m.width - l.right; width > 0 {
		if m.current() != nil {
			right, cursor = m.sessionView(width)
		} else {
			right = m.homeView(width)
		}
	}
	if m.inTab {
		if cursor != nil {
			cursor.X += l.right
		}
	} else {
		cursor = sideCursor
	}
	lines := make([]string, 0, m.height)
	for y := range h {
		s := ""
		if l.side > 0 {
			s = fill(at(side, y), l.side)
		}
		if l.right > l.side {
			s += dimStyle.Render("│")
		}
		if l.right < m.width {
			s += ansi.Truncate(at(right, y), m.width-l.right, "")
		}
		lines = append(lines, s)
	}
	return append(lines, dimStyle.Render(m.keys())), cursor
}

func at(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return ""
}

// fill makes a line exactly w columns wide.
func fill(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// keys is the bottom line: what can be pressed now.
func (m *model) keys() string {
	t := m.current()
	switch {
	case m.confirm != nil:
		return m.confirm.keys
	case m.inTab && t.pane.Scrolled() > 0:
		return fmt.Sprintf("%d lines back   Shift+PgDn or any key returns", t.pane.Scrolled())
	case m.inTab && t.ended:
		return "Enter connect again   Esc close tab   F12 servers"
	case m.inTab:
		return "F12 servers   Alt+1..9 tabs   Shift+PgUp scroll   Drag to copy"
	}
	esc := "Esc quit"
	if m.search.Value() != "" {
		esc = "Esc clear"
	}
	if t != nil {
		return "Enter connect   F12 back to session   ^W close tab   ^B hide list   ^N add   ^E edit   ^D remove   ^L login   " + esc
	}
	return "Enter connect   ^N add   ^E edit   ^D remove   ^L login   ^R refresh   " + esc
}

func (m *model) header() string {
	left, right := "zapssh", loginText(m.status)
	if m.loading {
		right = "refreshing · " + right
	}
	gap := max(1, m.width-ansi.StringWidth(left)-ansi.StringWidth(right))
	return titleStyle.Render(left) + strings.Repeat(" ", gap) + dimStyle.Render(right)
}

// clean makes text from elsewhere safe for one line of the terminal.
func clean(s string) string { return strings.ReplaceAll(pane.Clean(s), "\n", " ") }

// sideTop is the first row of the list: below the title, login and search.
const sideTop = 4

// listHeight is what remains between the top and the footer.
func (m *model) listHeight() int { return max(1, m.height-1-sideTop-1-len(m.footer(m.sideColumns()))) }

func (m *model) sideColumns() int { return max(1, m.layout().side) }

// footer is the question, message or address at the end of the list.
func (m *model) footer(w int) []string {
	text, style := m.message, goodStyle
	switch s, ok := m.selected(); {
	case m.confirm != nil:
		text, style = m.confirm.text+" y/N", badStyle
	case text != "":
		if m.bad {
			style = badStyle
		}
	case ok:
		text, style = s.User+"@"+s.Host, dimStyle
	}
	lines := strings.Split(ansi.Wrap(clean(text), max(1, w), ""), "\n")
	lines = lines[:min(len(lines), max(1, m.height/3))] // always leaves room for the list
	for i, l := range lines {
		lines[i] = style.Render(l)
	}
	return lines
}

// rows are the servers by position in shown, and a heading, as -1 minus the
// position of its first server, before each environment. pick is the row of
// the selected server.
func (m *model) rows() (rows []int, pick int) {
	rows = make([]int, 0, len(m.shown)+8)
	for i, s := range m.shown {
		if i == 0 || m.shown[i-1].Env != s.Env {
			rows = append(rows, -1-i)
		}
		if i == m.at {
			pick = len(rows)
		}
		rows = append(rows, i)
	}
	return rows, pick
}

func (m *model) sideView(w int) ([]string, *tea.Cursor) {
	const label = "Search: "
	title := titleStyle.Render("zapssh")
	if m.loading {
		title += dimStyle.Render(" refreshing...")
	}
	lines := []string{title, dimStyle.Render(loginText(m.status)), label + m.search.View(), ""}
	cursor := m.search.Cursor()
	if cursor != nil {
		cursor.X += len(label)
		cursor.Y = sideTop - 2
		if cursor.X >= w || m.confirm != nil {
			cursor = nil
		}
	}

	rows, pick := m.rows()
	h := m.listHeight()
	if pick < m.top || m.at == 0 {
		m.top = pick
	}
	if pick > 0 && m.top == pick && rows[pick-1] < 0 {
		m.top = pick - 1 // keep the heading in view
	}
	m.top = max(m.top, pick-h+1)
	m.top = max(0, min(m.top, len(rows)-h))
	open := map[string]bool{}
	for _, t := range m.tabs {
		open[t.name] = open[t.name] || !t.ended
	}
	for r := m.top; r < len(rows) && r < m.top+h; r++ {
		i := rows[r]
		if i < 0 {
			lines = append(lines, envStyle.Render(clean(m.shown[-1-i].Env)))
			continue
		}
		s := m.shown[i]
		mark, dot := "  ", "  "
		if open[s.FullName()] {
			dot = "● "
		}
		if i == m.at {
			mark = "> "
			lines = append(lines, pickStyle.Render(fill(mark+dot+clean(s.Name), w)))
			continue
		}
		lines = append(lines, mark+goodStyle.Render(dot)+clean(s.Name))
	}
	if len(rows) == 0 {
		switch {
		case m.search.Value() != "":
			lines = append(lines, dimStyle.Render("No server matches."), dimStyle.Render("Esc clears the search."))
		case m.loading:
			lines = append(lines, dimStyle.Render("Loading servers..."))
		}
	}
	for len(lines) < h+sideTop+1 {
		lines = append(lines, "")
	}
	return append(lines, m.footer(w)...), cursor
}

// homeView fills the right side while no session is open.
func (m *model) homeView(w int) []string {
	lines := []string{""}
	add := func(label, value string) {
		if value != "" {
			lines = append(lines, "  "+dimStyle.Render(fmt.Sprintf("%-9s", label))+clean(value))
		}
	}
	if s, ok := m.selected(); ok {
		lines = append(lines, "  "+titleStyle.Render(clean(s.FullName())), "")
		host := s.Host
		if s.Port != 0 && s.Port != 22 {
			host = fmt.Sprintf("%s:%d", s.Host, s.Port)
		}
		add("Host", host)
		add("User", s.User)
		add("Login", s.Auth)
		add("Bastion", s.Bastion)
		lines = append(lines, "", "  Press Enter or double-click to connect.")
	}
	return append(lines,
		"  Each server opens in its own tab here, and the",
		"  list stays beside it.",
		"",
		"  "+dimStyle.Render("F12       move between the list and a session"),
		"  "+dimStyle.Render("Alt+1..9  switch tabs"),
		"  "+dimStyle.Render("Drag      copy text from a session"),
	)
}

// tabLabel is a tab's place in the bar.
type tabLabel struct {
	tab      int
	text     string
	from, to int
}

// tabBar lays out the tabs that fit, always including the current one.
func (m *model) tabBar(w int) []tabLabel {
	label := func(i int) string {
		t := m.tabs[i]
		_, name, _ := strings.Cut(t.name, "/")
		state := ""
		if t.ended {
			state = "!"
		}
		return ansi.Truncate(fmt.Sprintf(" %d %s%s", i+1, clean(name), state), 24, "…") + " × "
	}
	first, used := m.tab, 0
	for i := m.tab; i >= 0; i-- {
		used += ansi.StringWidth(label(i)) + 1
		if used > w && i != m.tab {
			break
		}
		first = i
	}
	var bar []tabLabel
	x := 0
	for i := first; i < len(m.tabs); i++ {
		s := label(i)
		n := ansi.StringWidth(s)
		if x+n > w && i != m.tab {
			break
		}
		bar = append(bar, tabLabel{i, s, x, x + n})
		x += n + 1
	}
	return bar
}

func (m *model) sessionView(w int) ([]string, *tea.Cursor) {
	var bar strings.Builder
	for _, l := range m.tabBar(w) {
		style := dimStyle
		if l.tab == m.tab {
			style = envStyle
			if m.inTab {
				style = pickStyle
			}
		}
		bar.WriteString(style.Render(l.text) + " ")
	}
	t := m.current()
	lines := append([]string{bar.String()}, t.pane.Lines(t.sel)...)
	x, y, shape, blink, ok := t.pane.Cursor()
	if !ok || t.ended {
		return lines, nil
	}
	c := tea.NewCursor(x, y+1)
	c.Blink = blink
	switch shape {
	case cvt.CursorUnderline:
		c.Shape = tea.CursorUnderline
	case cvt.CursorBar:
		c.Shape = tea.CursorBar
	}
	return lines, c
}

func (m *model) formView() ([]string, *tea.Cursor) {
	f := m.form
	lines := []string{m.header(), "", envStyle.Render(f.title), ""}
	fields := f.visible()
	w := 0
	for _, x := range fields {
		w = max(w, len(x.label))
	}
	cur := f.current()
	var cursor *tea.Cursor
	for _, x := range fields {
		mark := "  "
		if x == cur {
			mark = "> "
		}
		value := x.input.View()
		switch {
		case x.options != nil:
			value = "< " + x.choice + " >"
		case x.fixed:
			value = dimStyle.Render(x.value())
		case x == cur:
			if cursor = x.input.Cursor(); cursor != nil {
				cursor.X += w + 4
				cursor.Y = len(lines)
			}
		}
		lines = append(lines, fmt.Sprintf("%s%-*s  %s", mark, w, x.label, value))
	}
	lines = append(lines, "", dimStyle.Render(cur.hint))
	switch {
	case m.busy:
		lines = append(lines, "Working...")
		cursor = nil
	case f.err != "":
		lines = append(lines, badStyle.Render(ansi.Wrap(clean(f.err), max(20, m.width), "")))
	default:
		lines = append(lines, "")
	}
	action := "save"
	if m.screen == onLogin {
		action = "log in"
	}
	lines = append(lines, dimStyle.Render("Tab next   Shift+Tab back   Ctrl+S "+action+"   Esc cancel"))
	return strings.Split(strings.Join(lines, "\n"), "\n"), cursor
}
