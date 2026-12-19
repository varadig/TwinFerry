package tui

import (
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
)

// keyNames are the labels of F1..F10 on the key bar, by F-key number.
var keyNames = [10]string{"Help", "Rename", "View", "Edit", "Copy", "Move", "MkDir", "Delete", "Menu", "Quit"}

func (u *UI) functionKey(n int) {
	switch n {
	case 1:
		u.showHelp()
	case 2:
		u.startRename()
	case 3:
		u.notify("The viewer is not available yet")
	case 4:
		u.notify("Editing is planned for version 2")
	case 5:
		u.copyDialog(false)
	case 6:
		u.copyDialog(true)
	case 7:
		u.mkdirDialog()
	case 8:
		u.deleteDialog()
	case 9:
		u.openMenu(u.active * (len(menuTitles) - 1))
	case 10:
		u.confirmQuit()
	}
}

// HandleKey processes one key press.
func (u *UI) HandleKey(ev *tcell.EventKey) {
	if d := u.topDialog(); d != nil {
		u.esc = false
		d.key(ev)
		return
	}
	escaped := u.esc
	u.esc = false
	// Terminals without F-keys send Esc+digit, sometimes read as Alt+digit.
	if ev.Key() == tcell.KeyRune && (escaped || ev.Modifiers()&tcell.ModAlt != 0) {
		if r := ev.Rune(); r >= '0' && r <= '9' {
			n := int(r - '0')
			if n == 0 {
				n = 10
			}
			u.menu.open = false
			u.functionKey(n)
			return
		}
	}
	if u.menu.open {
		u.menuKey(ev)
		return
	}
	p := u.pane()
	if p.rename != nil {
		u.renameKey(ev)
		return
	}
	ctrl, alt := ev.Modifiers()&tcell.ModCtrl != 0, ev.Modifiers()&tcell.ModAlt != 0

	// Typing filters the panel. Ctrl+Alt is AltGr, which types characters.
	if ev.Key() == tcell.KeyRune && ctrl == alt && !p.loading && unicode.IsPrint(ev.Rune()) {
		// Without a filter these four keys are commands.
		if p.filter != "" || !strings.ContainsRune(" +-*", ev.Rune()) {
			p.setFilter(p.filter + string(ev.Rune()))
			return
		}
	}
	if p.filter != "" {
		switch ev.Key() {
		case tcell.KeyEsc:
			p.setFilter("")
			return
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			r := []rune(p.filter)
			p.setFilter(string(r[:len(r)-1]))
			return
		}
	}

	switch ev.Key() {
	case tcell.KeyF1:
		if alt {
			u.locationDialog(0)
			return
		}
		u.functionKey(1)
	case tcell.KeyF2:
		if alt {
			u.locationDialog(1)
			return
		}
		u.functionKey(2)
	case tcell.KeyF3, tcell.KeyF4, tcell.KeyF6, tcell.KeyF7, tcell.KeyF8, tcell.KeyF9, tcell.KeyF10:
		u.functionKey(int(ev.Key()-tcell.KeyF1) + 1)
	case tcell.KeyF5:
		if ctrl {
			return // zoom applies to windows only
		}
		u.functionKey(5)
	case tcell.KeyDelete:
		u.deleteDialog()
	case tcell.KeyInsert:
		u.markAndAdvance()
	case tcell.KeyEsc:
		u.esc = true
		if p.loading && p.cancel != nil {
			p.cancel()
		}
	case tcell.KeyTab, tcell.KeyBacktab:
		u.active = 1 - u.active
	case tcell.KeyUp:
		p.moveCursor(-1)
	case tcell.KeyDown:
		p.moveCursor(1)
	case tcell.KeyLeft:
		p.moveCursor(-p.rows)
	case tcell.KeyRight:
		p.moveCursor(p.rows)
	case tcell.KeyPgUp:
		p.moveCursor(-p.rows * p.cols)
	case tcell.KeyPgDn:
		p.moveCursor(p.rows * p.cols)
	case tcell.KeyHome:
		p.cursor = 0
	case tcell.KeyEnd:
		p.moveCursor(len(p.entries))
	case tcell.KeyEnter:
		u.enter()
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		u.goUp()
	case tcell.KeyCtrlA:
		p.markMask("*", true)
	case tcell.KeyCtrlR:
		u.reload(p)
	case tcell.KeyCtrlU:
		u.swap()
	case tcell.KeyCtrlQ:
		u.queueDialog()
	case tcell.KeyCtrlL:
		u.logDialog()
	case tcell.KeyCtrlN:
		u.locationDialog(u.active)
	case tcell.KeyCtrlD:
		u.disconnect(p)
	case tcell.KeyCtrlC:
		u.confirmQuit()
	case tcell.KeyRune:
		// AltGr characters were handled above.
		switch r := ev.Rune(); {
		case ctrl && r >= '1' && r <= '3':
			p.view = []string{viewBrief, viewFull, viewDetailed}[r-'1']
		case r == ' ':
			u.space()
		case r == '+':
			u.maskDialog(true)
		case r == '-':
			u.maskDialog(false)
		case r == '*':
			p.invert()
		}
	}
}

// paste inserts text into the focused input.
func (u *UI) paste(s string) {
	s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
	if d := u.topDialog(); d != nil {
		if f, ok := d.focused().(*inputField); ok {
			f.insert(s)
		}
	} else if r := u.pane().rename; r != nil {
		r.insert(s)
	}
}

func (u *UI) markAndAdvance() {
	p := u.pane()
	if e, ok := p.current(); ok {
		p.toggle(e.Name)
		p.moveCursor(1)
	}
}

type mouseKind int

const (
	mouseDown mouseKind = iota
	mouseUp
	mouseDouble
	mouseRight
	mouseWheelUp
	mouseWheelDown
)

// HandleMouse processes a mouse action at a screen position.
func (u *UI) HandleMouse(kind mouseKind, x, y int, mods tcell.ModMask) {
	if d := u.topDialog(); d != nil {
		switch kind {
		case mouseDown:
			d.click(x, y)
		case mouseDouble:
			if l, ok := d.focused().(*listBox); ok && l.enter != nil {
				l.enter()
			}
		case mouseWheelUp, mouseWheelDown:
			by := 1
			if kind == mouseWheelUp {
				by = -1
			}
			for _, it := range d.items {
				if l, ok := it.(*listBox); ok {
					l.sel += by
					l.clamp()
				}
			}
		}
		return
	}
	if u.w < 1 {
		return
	}
	if kind == mouseDown && (y == 0 || u.menu.open) {
		u.menuClick(x, y)
		return
	}
	if kind == mouseDown && y == u.h-1 {
		u.keybarClick(x)
		return
	}
	at := -1
	for i, p := range u.panes {
		if x >= p.x && x < p.x+p.w && y >= p.y && y < p.y+p.h {
			at = i
		}
	}
	if at < 0 {
		u.dragPane = -1
		return
	}
	p := u.panes[at]
	i, onEntry := p.indexAt(x, y)
	switch kind {
	case mouseDown:
		u.active, u.dragPane, p.rename = at, -1, nil
		switch {
		case onEntry:
			p.cursor, u.dragPane = i, at
		case y == p.y+1:
			u.sortByClick(p, x)
		}
	case mouseUp:
		// Dragging onto the other pane copies, with Shift it moves.
		if u.dragPane >= 0 && u.dragPane != at {
			u.active = u.dragPane
			u.copyDialog(mods&tcell.ModShift != 0)
		}
		u.dragPane = -1
	case mouseDouble:
		if onEntry {
			u.active, p.cursor = at, i
			u.enter()
		}
	case mouseRight:
		if onEntry {
			u.active, p.cursor = at, i
			p.toggle(p.entries[i].Name)
		}
	case mouseWheelUp:
		p.moveCursor(-3)
	case mouseWheelDown:
		p.moveCursor(3)
	}
}

func (u *UI) sortByClick(p *pane, x int) {
	col := p.x + 1
	for _, c := range p.columns(p.w-2, u.opts.Settings.UI.ISODate) {
		if x >= col && x < col+c.width && c.sort != "" {
			u.sortBy(p, c.sort)
			return
		}
		col += c.width + 1
	}
}

// sortBy selects a column, or reverses the order when it is selected already.
func (u *UI) sortBy(p *pane, column string) {
	if p.sort == column {
		p.desc = !p.desc
	} else {
		p.sort, p.desc = column, false
	}
	p.resort()
}
