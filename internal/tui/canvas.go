package tui

import (
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/varadig/TwinFerry/internal/look"
)

// canvas draws cells on a screen by colour role.
type canvas struct {
	screen    tcell.Screen
	theme     *look.Theme
	glyphs    look.Glyphs
	truecolor bool
	w, h      int
}

func (c *canvas) style(r look.Role) tcell.Style { return c.theme.Style(r, c.truecolor) }

func (c *canvas) set(x, y int, r rune, role look.Role) {
	if r == 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	c.screen.SetContent(x, y, r, nil, c.style(role))
}

func runeWidth(r rune) int {
	if r < 0x80 {
		return 1
	}
	return tview.TaggedStringWidth(tview.Escape(string(r)))
}

func textWidth(s string) int {
	n := 0
	for _, r := range printable(s) {
		n += runeWidth(r)
	}
	return n
}

// printable keeps names sent by a server from emitting terminal controls.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return '?'
		}
		return r
	}, s)
}

// text writes s clipped to width cells and returns the cells used.
func (c *canvas) text(x, y, width int, s string, role look.Role) int {
	used := 0
	lastX := -1
	for _, r := range printable(s) {
		w := runeWidth(r)
		if w == 0 {
			if lastX >= 0 && lastX < c.w {
				cell, style, _ := c.screen.Get(lastX, y)
				c.screen.Put(lastX, y, cell+string(r), style)
			}
			continue
		}
		if used+w > width {
			break
		}
		lastX = x + used
		c.set(lastX, y, r, role)
		used += w
	}
	return used
}

// field writes s and fills the rest of width with blanks.
func (c *canvas) field(x, y, width int, s string, role look.Role) {
	for i := c.text(x, y, width, s, role); i < width; i++ {
		c.set(x+i, y, ' ', role)
	}
}

func (c *canvas) right(x, y, width int, s string, role look.Role) {
	pad := max(0, width-textWidth(s))
	c.fill(x, y, pad, 1, ' ', role)
	c.text(x+pad, y, width-pad, s, role)
}

func (c *canvas) fill(x, y, w, h int, r rune, role look.Role) {
	for dy := range h {
		for dx := range w {
			c.set(x+dx, y+dy, r, role)
		}
	}
}

// frame draws the border of a box, double or single lined.
func (c *canvas) frame(x, y, w, h int, double bool, role look.Role) {
	g := c.glyphs
	tl, tr, bl, br, hor, ver := g.TopLeft, g.TopRight, g.BottomLeft, g.BottomRight, g.Horizontal, g.Vertical
	if !double {
		tl, tr, bl, br, hor, ver = g.SingleTopLeft, g.SingleTopRight, g.SingleBottomLeft, g.SingleBottomRight, g.Line, g.Column
	}
	for i := 1; i < w-1; i++ {
		c.set(x+i, y, hor, role)
		c.set(x+i, y+h-1, hor, role)
	}
	for i := 1; i < h-1; i++ {
		c.set(x, y+i, ver, role)
		c.set(x+w-1, y+i, ver, role)
	}
	c.set(x, y, tl, role)
	c.set(x+w-1, y, tr, role)
	c.set(x, y+h-1, bl, role)
	c.set(x+w-1, y+h-1, br, role)
}

// shadow darkens two columns right of a box and one row below, keeping glyphs.
func (c *canvas) shadow(x, y, w, h int) {
	style := c.style(look.Shadow)
	dim := func(x, y int) {
		if x < c.w && y < c.h {
			cell, _, _ := c.screen.Get(x, y)
			c.screen.Put(x, y, cell, style)
		}
	}
	for dy := 1; dy <= h; dy++ {
		dim(x+w, y+dy)
		dim(x+w+1, y+dy)
	}
	for dx := 2; dx < w; dx++ {
		dim(x+dx, y+h)
	}
}

// hotkey splits a "~C~opy" label into its plain text, the position of the
// marked letter and that letter in lower case.
func hotkey(label string) (string, int, rune) {
	parts := strings.SplitN(label, "~", 3)
	if len(parts) != 3 || parts[1] == "" {
		return label, -1, 0
	}
	return parts[0] + parts[1] + parts[2], len([]rune(parts[0])), unicode.ToLower([]rune(parts[1])[0])
}

func (c *canvas) label(x, y int, label string, base, hot look.Role) int {
	plain, at, _ := hotkey(label)
	used := 0
	for i, r := range []rune(plain) {
		role := base
		if i == at {
			role = hot
		}
		used += c.text(x+used, y, c.w, string(r), role)
	}
	return used
}
