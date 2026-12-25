package pane

import (
	"strings"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Point is a place in the text. Lines above the screen have a negative Y, so
// a point stays on its text while the view scrolls.
type Point struct{ X, Y int }

// Selection is text marked with the mouse, both ends included.
type Selection struct{ From, To Point }

// At returns the point shown at a position within the pane.
func (p *Pane) At(x, y int) Point { return Point{x, y - p.emu.ScrollOffset()} }

// Text returns the selected text.
func (p *Pane) Text(s Selection) string {
	return p.emu.Text(uv.Pos(s.From.X, s.From.Y), uv.Pos(s.To.X, s.To.Y))
}

// Lines returns what the pane shows, one string per row, marking sel if set.
func (p *Pane) Lines(sel *Selection) []string {
	p.mu.Lock()
	w, h := p.w, p.h
	p.mu.Unlock()
	lines := strings.Split(strings.ReplaceAll(p.emu.Render(), "\r", ""), "\n")
	for len(lines) < h {
		lines = append(lines, "")
	}
	lines = lines[:h]
	if sel == nil {
		return lines
	}
	from, to := sel.From, sel.To
	if to.Y < from.Y || to.Y == from.Y && to.X < from.X {
		from, to = to, from
	}
	off := p.emu.ScrollOffset()
	for i, l := range lines {
		y := i - off
		if y < from.Y || y > to.Y {
			continue
		}
		a, b := 0, w
		if y == from.Y {
			a = from.X
		}
		if y == to.Y {
			b = min(w, to.X+1)
		}
		if pad := w - ansi.StringWidth(l); pad > 0 {
			l += strings.Repeat(" ", pad)
		}
		lines[i] = ansi.Cut(l, 0, a) + "\x1b[0;7m" + ansi.Strip(ansi.Cut(l, a, b)) + "\x1b[0m" + ansi.Cut(l, b, w)
	}
	return lines
}

// Cursor returns the cursor, or false if it is hidden or scrolled away.
func (p *Pane) Cursor() (x, y int, style cvt.CursorStyle, blink, ok bool) {
	if p.emu.CursorHidden() || p.emu.ScrollOffset() > 0 {
		return 0, 0, 0, false, false
	}
	pos := p.emu.CursorPosition()
	style, blink = p.emu.CursorStyle()
	return pos.X, pos.Y, style, blink, true
}

// Scrolled reports how many lines the view is above the newest output.
func (p *Pane) Scrolled() int { return p.emu.ScrollOffset() }
