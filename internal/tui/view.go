package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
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

// listHeight is what remains beside the header, search, two blank lines,
// message and keys.
func (m *model) listHeight() int { return max(1, m.height-5-len(m.messageLines())) }

func (m *model) View() tea.View {
	var lines []string
	var cursor *tea.Cursor
	if m.form != nil {
		lines, cursor = m.formView()
	} else {
		lines, cursor = m.listView()
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = "velosh"
	if cursor != nil && cursor.X < m.width && cursor.Y < len(lines) {
		v.Cursor = cursor
	}
	return v
}

func (m *model) header() string {
	left, right := "velosh", m.status.String()
	if m.loading {
		right = "refreshing · " + right
	}
	gap := max(1, m.width-ansi.StringWidth(left)-ansi.StringWidth(right))
	return titleStyle.Render(left) + strings.Repeat(" ", gap) + dimStyle.Render(right)
}

// clean makes text from elsewhere safe for one line of the terminal.
func clean(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\n", " ")
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 {
			return -1
		}
		return r
	}, s)
}

func (m *model) listView() ([]string, *tea.Cursor) {
	const label = "Search: "
	lines := []string{m.header(), label + m.search.View(), ""}
	cursor := m.search.Cursor()
	if cursor != nil {
		cursor.X += len(label)
		cursor.Y = 1
	}

	// Rows are environment headings and servers. A row number is needed for
	// the selection so scrolling can keep it, and its heading, in view.
	type row struct{ server int } // -1 is a heading for the next server
	rows := make([]row, 0, len(m.shown)+8)
	nameW, hostW, userW := 0, 0, 0
	pick := 0
	for i, s := range m.shown {
		if i == 0 || m.shown[i-1].Env != s.Env {
			rows = append(rows, row{-1 - i})
		}
		if i == m.at {
			pick = len(rows)
		}
		rows = append(rows, row{i})
		nameW, hostW, userW = max(nameW, len(s.Name)), max(hostW, len(s.Host)), max(userW, len(s.User))
	}
	h := m.listHeight()
	if pick < m.top || m.at == 0 {
		m.top = pick
	}
	if pick > 0 && m.top == pick && rows[pick-1].server < 0 {
		m.top = pick - 1
	}
	m.top = max(m.top, pick-h+1)
	m.top = max(0, min(m.top, len(rows)-h))
	for r := m.top; r < len(rows) && r < m.top+h; r++ {
		if i := rows[r].server; i < 0 {
			lines = append(lines, envStyle.Render(m.shown[-1-i].Env))
		} else {
			s := m.shown[i]
			l := fmt.Sprintf("  %-*s   %-*s   %-*s   %s", nameW, clean(s.Name), hostW, clean(s.Host), userW, clean(s.User), clean(s.Auth))
			if s.Bastion != "" {
				l += " via " + clean(s.Bastion)
			}
			if i == m.at {
				l = pickStyle.Render(">" + l[1:])
			}
			lines = append(lines, l)
		}
	}
	if len(rows) == 0 {
		switch {
		case m.search.Value() != "":
			lines = append(lines, dimStyle.Render("  No server matches. Esc clears the search."))
		case m.loading:
			lines = append(lines, dimStyle.Render("  Loading servers..."))
		}
	}
	for len(lines) < h+3 {
		lines = append(lines, "")
	}
	msg, keys := m.messageLines(), "Enter connect   Ctrl+N add   Ctrl+E edit   Ctrl+D remove   Ctrl+L login   Ctrl+R refresh   Esc quit"
	if m.search.Value() != "" {
		keys = strings.Replace(keys, "Esc quit", "Esc clear", 1)
	}
	if ansi.StringWidth(keys) > m.width {
		keys = "Enter connect  ^N add  ^E edit  ^D remove  ^L login  ^R refresh  Esc quit"
	}
	if m.screen == onRemove {
		q := "Remove " + m.target.FullName()
		if m.target.Env != "personal" {
			q += " for everyone who uses it"
		}
		msg, keys, cursor = []string{badStyle.Render(q + "? y/N")}, "Y remove   N keep", nil
	}
	lines = append(append(lines, ""), msg...)
	return append(lines, dimStyle.Render(keys)), cursor
}

// messageLines wraps a long message, but always leaves room for the list.
func (m *model) messageLines() []string {
	style := goodStyle
	if m.bad {
		style = badStyle
	}
	lines := strings.Split(ansi.Wrap(clean(m.message), max(1, m.width), ""), "\n")
	lines = lines[:min(len(lines), max(1, m.height/4))]
	for i, l := range lines {
		lines[i] = style.Render(l)
	}
	return lines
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
