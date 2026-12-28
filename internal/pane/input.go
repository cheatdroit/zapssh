package pane

import (
	"strings"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/cheatdroit/zapssh/internal/tty"
)

// question is asked in the pane, such as for a password.
type question struct {
	hide   bool
	typed  []rune
	answer chan answer // has room for the one answer
}

type answer struct {
	text string
	err  error
}

// Ask shows prompt and returns the line typed in the pane.
func (p *Pane) Ask(prompt string, hide bool) (string, error) {
	q := &question{hide: hide, answer: make(chan answer, 1)}
	p.mu.Lock()
	if p.closed || p.question != nil {
		p.mu.Unlock()
		return "", tty.ErrCanceled
	}
	p.question = q
	p.mu.Unlock()
	p.Print(prompt)
	a := <-q.answer
	return a.text, a.err
}

// CancelAsk ends a question nobody will answer any more.
func (p *Pane) CancelAsk() { p.finish(answer{err: tty.ErrCanceled}) }

// Connected does nothing; the pane shows no difference.
func (p *Pane) Connected() {}

func (p *Pane) finish(a answer) {
	p.mu.Lock()
	q := p.question
	p.question = nil
	p.mu.Unlock()
	if q != nil {
		p.Print("\n")
		q.answer <- a
	}
}

// edit changes the answer being typed. It reports false if nothing is asked.
func (p *Pane) edit(change func(typed []rune) []rune) bool {
	p.mu.Lock()
	q := p.question
	if q == nil {
		p.mu.Unlock()
		return false
	}
	old := string(q.typed)
	q.typed = change(q.typed)
	now, hide := string(q.typed), q.hide
	p.mu.Unlock()
	if !hide && old != now {
		erase := strings.Repeat("\b \b", ansi.StringWidth(old))
		_, _ = p.emu.Write([]byte(erase + now))
		p.changed()
	}
	return true
}

func printable(s string) []rune { return []rune(strings.ReplaceAll(Clean(s), "\n", "")) }

// Key passes on a key press.
func (p *Pane) Key(k uv.KeyPressEvent) {
	p.emu.SetScrollOffset(0)
	if !p.edit(func(t []rune) []rune { return t }) {
		p.emu.SendKey(k)
		return
	}
	switch key := uv.Key(k); key.String() {
	case "enter", "kpenter", "ctrl+j":
		p.mu.Lock()
		var text string
		if p.question != nil {
			text = string(p.question.typed)
		}
		p.mu.Unlock()
		p.finish(answer{text: text})
	case "ctrl+c", "ctrl+d", "esc":
		p.CancelAsk()
	case "backspace", "ctrl+h":
		p.edit(func(t []rune) []rune { return t[:max(0, len(t)-1)] })
	case "ctrl+u":
		p.edit(func([]rune) []rune { return nil })
	default:
		p.edit(func(t []rune) []rune { return append(t, printable(key.Text)...) })
	}
}

// Paste passes on pasted text.
func (p *Pane) Paste(text string) {
	p.emu.SetScrollOffset(0)
	// An escape code in the text could pretend that the paste has ended, and
	// make the shell run what follows.
	text = strings.NewReplacer("\x1b", "", "\u009b", "", "\r\n", "\n").Replace(text)
	line, _, _ := strings.Cut(text, "\n")
	if !p.edit(func(t []rune) []rune { return append(t, printable(line)...) }) {
		// As in other terminals, a line break is sent as Enter.
		p.emu.Paste(strings.ReplaceAll(text, "\n", "\r"))
	}
}

// WantsMouse reports whether the remote program handles the mouse itself.
func (p *Pane) WantsMouse() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, on := range p.mouse {
		if on {
			return true
		}
	}
	return false
}

// Mouse passes on a mouse event. Positions are within the pane.
func (p *Pane) Mouse(e uv.MouseEvent) { p.emu.SendMouse(e) }

// Wheel scrolls by lines, up when positive. Full-screen programs scroll
// themselves, so they get arrow keys instead.
func (p *Pane) Wheel(lines int) {
	if !p.emu.IsAltScreen() {
		p.Scroll(lines)
		return
	}
	key := cvt.KeyPressEvent{Code: cvt.KeyUp}
	if lines < 0 {
		key.Code, lines = cvt.KeyDown, -lines
	}
	for range lines {
		p.emu.SendKey(key)
	}
}

// Scroll moves the view back through earlier output, or forward if negative.
func (p *Pane) Scroll(lines int) {
	p.emu.SetScrollOffset(max(0, p.emu.ScrollOffset()+lines))
}
