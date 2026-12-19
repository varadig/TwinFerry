package tui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/varadig/TwinFerry/internal/look"
)

var menuTitles = []string{"~L~eft", "~F~iles", "~C~ommands", "Co~n~nection", "~O~ptions", "~R~ight"}

type menuItem struct {
	label    string // empty is a separator
	shortcut string
	action   func() // nil is disabled
}

type menuState struct {
	open   bool
	title  int
	item   int
	items  []menuItem
	starts []int
	// Geometry of the open drop-down.
	x, w int
}

var separator = menuItem{}

func (u *UI) paneMenu(i int) []menuItem {
	p := u.panes[i]
	view := func(v string) func() { return func() { p.view = v } }
	sortBy := func(s string) func() { return func() { u.sortBy(p, s) } }
	mark := func(on bool, label string) string {
		if on {
			return "• " + label
		}
		return "  " + label
	}
	return []menuItem{
		{"  ~C~hange location" + "…", fmt.Sprintf("Alt+F%d", i+1), func() { u.locationDialog(i) }},
		separator,
		{mark(p.view == viewBrief, "~B~rief"), "Ctrl+1", view(viewBrief)},
		{mark(p.view == viewFull, "~F~ull"), "Ctrl+2", view(viewFull)},
		{mark(p.view == viewDetailed, "~D~etailed"), "Ctrl+3", view(viewDetailed)},
		separator,
		{mark(p.sort == sortName, "Sort by ~n~ame"), "", sortBy(sortName)},
		{mark(p.sort == sortExt, "Sort by e~x~tension"), "", sortBy(sortExt)},
		{mark(p.sort == sortSize, "Sort by ~s~ize"), "", sortBy(sortSize)},
		{mark(p.sort == sortDate, "Sort by da~t~e"), "", sortBy(sortDate)},
		separator,
		{"  ~R~efresh", "Ctrl+R", func() { u.reload(p) }},
	}
}

func (u *UI) menuItems(title int) []menuItem {
	ui := &u.opts.Settings.UI
	switch title {
	case 0:
		return u.paneMenu(0)
	case 1:
		return []menuItem{
			{"Re~n~ame", "F2", u.startRename},
			{"~V~iew", "F3", nil},
			{"~C~opy" + "…", "F5", func() { u.copyDialog(false) }},
			{"~M~ove" + "…", "F6", func() { u.copyDialog(true) }},
			{"Make ~d~irectory" + "…", "F7", u.mkdirDialog},
			{"D~e~lete" + "…", "F8", u.deleteDialog},
			{"~P~roperties", "Alt+Enter", nil},
			separator,
			{"~Q~uit", "F10", u.confirmQuit},
		}
	case 2:
		return []menuItem{
			{"Select ~a~ll", "Ctrl+A", func() { u.pane().markMask("*", true) }},
			{"~S~elect by mask" + "…", "+", func() { u.maskDialog(true) }},
			{"~U~nselect by mask" + "…", "-", func() { u.maskDialog(false) }},
			{"~I~nvert selection", "*", func() { u.pane().invert() }},
			separator,
			{"S~w~ap panels", "Ctrl+U", u.swap},
			{"~G~o to directory" + "…", "", u.gotoDialog},
			{"~Q~ueue", "Ctrl+Q", u.queueDialog},
			{"~L~og", "Ctrl+L", u.logDialog},
		}
	case 3:
		var disconnect func()
		if u.pane().sess.remote() {
			disconnect = func() { u.disconnect(u.pane()) }
		}
		return []menuItem{
			{"~C~onnect" + "…", "Ctrl+N", func() { u.locationDialog(u.active) }},
			{"~D~isconnect", "Ctrl+D", disconnect},
			{"~S~ite manager" + "…", "", u.siteManager},
		}
	case 4:
		return []menuItem{
			{"~T~heme" + "…", "", u.themeDialog},
			{boolMark(u.ascii) + "~A~SCII frames", "", func() {
				ui.Glyphs = map[bool]string{true: "unicode", false: "ascii"}[u.ascii]
				u.applyLook()
			}},
			{boolMark(ui.ISODate) + "~I~SO dates", "", func() { ui.ISODate = !ui.ISODate }},
		}
	default:
		return u.paneMenu(1)
	}
}

func boolMark(on bool) string {
	if on {
		return "• "
	}
	return "  "
}

func (u *UI) openMenu(title int) {
	u.menu.open, u.menu.title = true, title
	u.menu.items = u.menuItems(title)
	u.menu.item = slices.IndexFunc(u.menu.items, func(m menuItem) bool { return m.action != nil })
}

func (u *UI) menuMove(by int) {
	n := len(u.menu.items)
	for range n {
		u.menu.item = (u.menu.item + by + n) % n
		if u.menu.items[u.menu.item].label != "" {
			return
		}
	}
}

func (u *UI) menuRun(i int) {
	if i < 0 || i >= len(u.menu.items) || u.menu.items[i].action == nil {
		return
	}
	u.menu.open = false
	u.menu.items[i].action()
}

func (u *UI) menuKey(ev *tcell.EventKey) {
	n := len(menuTitles)
	switch ev.Key() {
	case tcell.KeyEsc, tcell.KeyF9, tcell.KeyF10:
		u.menu.open = false
		u.esc = ev.Key() == tcell.KeyEsc
	case tcell.KeyLeft:
		u.openMenu((u.menu.title + n - 1) % n)
	case tcell.KeyRight:
		u.openMenu((u.menu.title + 1) % n)
	case tcell.KeyUp:
		u.menuMove(-1)
	case tcell.KeyDown:
		u.menuMove(1)
	case tcell.KeyEnter:
		u.menuRun(u.menu.item)
	case tcell.KeyRune:
		r := unicode.ToLower(ev.Rune())
		for i, m := range u.menu.items {
			if _, at, k := hotkey(m.label); at >= 0 && k == r {
				u.menuRun(i)
				return
			}
		}
		for i, title := range menuTitles {
			if _, at, k := hotkey(title); at >= 0 && k == r {
				u.openMenu(i)
				return
			}
		}
	}
}

func (u *UI) menuClick(x, y int) {
	if y == 0 {
		for i := len(u.menu.starts) - 1; i >= 0; i-- {
			if x >= u.menu.starts[i] {
				plain, _, _ := hotkey(menuTitles[i])
				if x < u.menu.starts[i]+textWidth(plain)+2 {
					u.openMenu(i)
					return
				}
				break
			}
		}
	} else if x > u.menu.x && x < u.menu.x+u.menu.w-1 && y >= 2 && y-2 < len(u.menu.items) {
		u.menuRun(y - 2)
		return
	}
	u.menu.open = false
}

func (u *UI) drawMenu(c *canvas) {
	c.fill(0, 0, c.w, 1, ' ', look.Menubar)
	u.menu.starts = u.menu.starts[:0]
	x := 0
	for i, title := range menuTitles {
		plain, _, _ := hotkey(title)
		base, hot := look.Menubar, look.MenubarHotkey
		if u.menu.open && u.menu.title == i {
			base, hot = look.MenubarSelected, look.MenubarSelected
		}
		u.menu.starts = append(u.menu.starts, x)
		w := textWidth(plain) + 2
		c.fill(x, 0, w, 1, ' ', base)
		c.label(x+1, 0, title, base, hot)
		x += w
	}
	clock := u.now().Format("15:04:05")
	c.text(c.w-len(clock)-1, 0, len(clock), clock, look.MenubarClock)
	if !u.menu.open {
		return
	}

	width := 0
	for _, m := range u.menu.items {
		plain, _, _ := hotkey(m.label)
		width = max(width, textWidth(plain)+textWidth(m.shortcut)+3)
	}
	w, h := width+4, len(u.menu.items)+2
	x = min(u.menu.starts[u.menu.title], c.w-w-2)
	u.menu.x, u.menu.w = x, w
	c.fill(x, 1, w, h, ' ', look.Menu)
	c.frame(x, 1, w, h, false, look.MenuFrame)
	c.shadow(x, 1, w, h)
	for i, m := range u.menu.items {
		y := 2 + i
		if m.label == "" {
			c.set(x, y, c.glyphs.TeeLeft, look.MenuFrame)
			c.set(x+w-1, y, c.glyphs.TeeRight, look.MenuFrame)
			for dx := 1; dx < w-1; dx++ {
				c.set(x+dx, y, c.glyphs.Line, look.MenuFrame)
			}
			continue
		}
		base, hot, short := look.Menu, look.MenuHotkey, look.MenuShortcut
		switch {
		case i == u.menu.item:
			base, hot, short = look.MenuSelected, look.MenuSelected, look.MenuSelected
		case m.action == nil:
			base, hot, short = look.MenuDisabled, look.MenuDisabled, look.MenuDisabled
		}
		c.fill(x+1, y, w-2, 1, ' ', base)
		c.label(x+2, y, strings.ReplaceAll(m.label, "•", string(c.glyphs.Bullet)), base, hot)
		c.right(x+w-2-textWidth(m.shortcut), y, textWidth(m.shortcut), m.shortcut, short)
	}
}

// keySlots splits the bar into ten slots, spreading spare columns evenly.
func keySlots(width int) []int {
	starts := make([]int, 11)
	for i := range starts {
		starts[i] = i * width / 10
	}
	return starts
}

func (u *UI) drawKeybar(c *canvas, y int) {
	starts := keySlots(c.w)
	for i, label := range keyNames {
		x, w := starts[i], starts[i+1]-starts[i]
		num := fmt.Sprint(i + 1)
		c.text(x, y, len(num), num, look.KeybarNum)
		c.field(x+len(num), y, w-len(num), label, look.KeybarLabel)
	}
}

func (u *UI) keybarClick(x int) {
	starts := keySlots(u.w)
	for i := 9; i >= 0; i-- {
		if x >= starts[i] {
			u.functionKey(i + 1)
			return
		}
	}
}
