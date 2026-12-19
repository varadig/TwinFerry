package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/varadig/TwinFerry/internal/look"
)

// widget is one row block of a dialog.
type widget interface {
	height() int
	draw(c *canvas, x, y, w int, focused bool)
	focusable() bool
	key(ev *tcell.EventKey) bool
	click(dx, dy int) bool
}

// textBlock shows fixed lines; it is wrapped by the dialog that owns it.
type textBlock struct {
	lines []string
	role  look.Role // "" means the dialog's own colour
	hint  bool
}

func text(lines ...string) *textBlock { return &textBlock{lines: lines} }

func (t *textBlock) height() int              { return len(t.lines) }
func (t *textBlock) focusable() bool          { return false }
func (t *textBlock) key(*tcell.EventKey) bool { return false }
func (t *textBlock) click(int, int) bool      { return false }
func (t *textBlock) draw(c *canvas, x, y, w int, _ bool) {
	for i, line := range t.lines {
		role := t.role
		if role == "" {
			role = look.Dialog
		}
		if t.hint {
			c.field(x, y+i, w, " "+line, role)
		} else {
			c.text(x, y+i, w, line, role)
		}
	}
}

// inputField is a one line text input, optionally preceded by a label.
type inputField struct {
	label  string
	labelW int
	value  []rune
	cur    int
	masked bool
	scroll int
	inputX int
}

func input(label, value string) *inputField {
	return &inputField{label: label, value: []rune(value), cur: len([]rune(value))}
}

func (f *inputField) String() string  { return string(f.value) }
func (f *inputField) height() int     { return 1 }
func (f *inputField) focusable() bool { return true }

func (f *inputField) draw(c *canvas, x, y, w int, focused bool) {
	labelW := max(f.labelW, textWidth(f.label))
	if labelW > 0 {
		c.text(x, y, labelW, f.label, look.Dialog)
		labelW++
	}
	f.inputX = labelW
	x, w = x+labelW, w-labelW
	role := look.DialogInput
	if focused {
		role = look.DialogInputFocused
	}
	f.scroll = min(f.scroll, f.cur)
	f.scroll = max(f.scroll, f.cur-w+1)
	shown := f.value[f.scroll:]
	if f.masked {
		shown = []rune(strings.Repeat("*", len(shown)))
	}
	c.field(x, y, w, string(shown), role)
	if focused {
		c.screen.ShowCursor(x+textWidth(string(shown[:f.cur-f.scroll])), y)
	}
}

func (f *inputField) insert(s string) {
	r := []rune(s)
	f.value = slices.Insert(f.value, f.cur, r...)
	f.cur += len(r)
}

func (f *inputField) key(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyRune:
		if ev.Modifiers()&tcell.ModAlt != 0 {
			return false
		}
		f.insert(string(ev.Rune()))
	case tcell.KeyLeft:
		f.cur = max(0, f.cur-1)
	case tcell.KeyRight:
		f.cur = min(len(f.value), f.cur+1)
	case tcell.KeyHome:
		f.cur = 0
	case tcell.KeyEnd:
		f.cur = len(f.value)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if f.cur > 0 {
			f.cur--
			f.value = slices.Delete(f.value, f.cur, f.cur+1)
		}
	case tcell.KeyDelete:
		if f.cur < len(f.value) {
			f.value = slices.Delete(f.value, f.cur, f.cur+1)
		}
	case tcell.KeyCtrlU:
		f.value, f.cur = f.value[:0], 0
	default:
		return false
	}
	return true
}

func (f *inputField) click(dx, _ int) bool {
	if dx >= f.inputX {
		f.cur = min(len(f.value), f.scroll+dx-f.inputX)
	}
	return true
}

// checkRow is one or more check boxes side by side; left and right choose one.
type checkRow struct {
	label  string
	names  []string
	on     []bool
	sel    int
	starts []int
}

func checks(label string, names []string, on ...bool) *checkRow {
	state := make([]bool, len(names))
	copy(state, on)
	return &checkRow{label: label, names: names, on: state}
}

func check(name string, on bool) *checkRow { return checks("", []string{name}, on) }

func (r *checkRow) height() int     { return 1 }
func (r *checkRow) focusable() bool { return true }

func (r *checkRow) draw(c *canvas, x, y, _ int, focused bool) {
	start := x
	if r.label != "" {
		x += c.text(x, y, c.w, r.label+" ", look.Dialog)
	}
	r.starts = r.starts[:0]
	for i, name := range r.names {
		box := "[ ] "
		if r.on[i] {
			box = "[x] "
		}
		role := look.DialogCheck
		if focused && i == r.sel {
			role = look.DialogCheckFocused
		}
		r.starts = append(r.starts, x-start)
		x += c.text(x, y, c.w, box+name, role) + 2
	}
}

func (r *checkRow) key(ev *tcell.EventKey) bool {
	switch {
	case ev.Key() == tcell.KeyRune && ev.Rune() == ' ':
		r.on[r.sel] = !r.on[r.sel]
	case ev.Key() == tcell.KeyLeft && len(r.names) > 1:
		r.sel = (r.sel + len(r.names) - 1) % len(r.names)
	case ev.Key() == tcell.KeyRight && len(r.names) > 1:
		r.sel = (r.sel + 1) % len(r.names)
	default:
		return false
	}
	return true
}

func (r *checkRow) click(dx, _ int) bool {
	for i := len(r.starts) - 1; i >= 0; i-- {
		if dx >= r.starts[i] {
			r.sel = i
			r.on[i] = !r.on[i]
			break
		}
	}
	return true
}

// radioRow picks one of a few options; disabled ones are skipped.
type radioRow struct {
	label    string
	names    []string
	disabled []bool
	sel      int
	starts   []int
}

func radio(label string, names ...string) *radioRow {
	return &radioRow{label: label, names: names, disabled: make([]bool, len(names))}
}

func (r *radioRow) height() int     { return 1 }
func (r *radioRow) focusable() bool { return true }

func (r *radioRow) draw(c *canvas, x, y, _ int, focused bool) {
	start := x
	x += c.text(x, y, c.w, r.label+"  ", look.Dialog)
	r.starts = r.starts[:0]
	for i, name := range r.names {
		mark := "( ) "
		if i == r.sel {
			mark = "(" + string(c.glyphs.Bullet) + ") "
		}
		if r.disabled[i] {
			mark = " -  "
		}
		role := look.DialogCheck
		if focused && i == r.sel {
			role = look.DialogCheckFocused
		}
		r.starts = append(r.starts, x-start)
		x += c.text(x, y, c.w, mark+name, role) + 3
	}
}

func (r *radioRow) step(d int) {
	for range r.names {
		r.sel = (r.sel + d + len(r.names)) % len(r.names)
		if !r.disabled[r.sel] {
			return
		}
	}
}

func (r *radioRow) key(ev *tcell.EventKey) bool {
	switch {
	case ev.Key() == tcell.KeyLeft:
		r.step(-1)
	case ev.Key() == tcell.KeyRight, ev.Key() == tcell.KeyRune && ev.Rune() == ' ':
		r.step(1)
	default:
		return false
	}
	return true
}

func (r *radioRow) click(dx, _ int) bool {
	for i := len(r.starts) - 1; i >= 0; i-- {
		if dx >= r.starts[i] && !r.disabled[i] {
			r.sel = i
			break
		}
	}
	return true
}

// choiceRow cycles through values in place.
type choiceRow struct {
	label  string
	values []string
	sel    int
}

func choice(label string, values ...string) *choiceRow {
	return &choiceRow{label: label, values: values}
}

func (r *choiceRow) height() int     { return 1 }
func (r *choiceRow) focusable() bool { return true }

func (r *choiceRow) draw(c *canvas, x, y, _ int, focused bool) {
	x += c.text(x, y, c.w, r.label+" ", look.Dialog)
	role := look.DialogInput
	if focused {
		role = look.DialogInputFocused
	}
	width := 0
	for _, v := range r.values {
		width = max(width, textWidth(v))
	}
	c.text(x, y, c.w, "[ ", role)
	c.field(x+2, y, width+1, r.values[r.sel], role)
	c.text(x+width+3, y, c.w, string(c.glyphs.SortDesc)+"]", role)
}

func (r *choiceRow) key(ev *tcell.EventKey) bool {
	n := len(r.values)
	switch {
	case ev.Key() == tcell.KeyLeft:
		r.sel = (r.sel + n - 1) % n
	case ev.Key() == tcell.KeyRight, ev.Key() == tcell.KeyRune && ev.Rune() == ' ':
		r.sel = (r.sel + 1) % n
	default:
		return false
	}
	return true
}

func (r *choiceRow) click(int, int) bool {
	r.sel = (r.sel + 1) % len(r.values)
	return true
}

// listBox is a scrolling list.
type listBox struct {
	rows     int
	items    []string
	roles    []look.Role // optional per item
	sel, top int
	enter    func()
}

func (l *listBox) height() int     { return l.rows }
func (l *listBox) focusable() bool { return true }

func (l *listBox) clamp() {
	l.sel = max(0, min(l.sel, len(l.items)-1))
	l.top = max(0, min(l.top, l.sel))
	l.top = max(l.top, l.sel-l.rows+1)
}

func (l *listBox) draw(c *canvas, x, y, w int, focused bool) {
	l.clamp()
	for i := range l.rows {
		n := l.top + i
		role, line := look.DialogList, ""
		if n < len(l.items) {
			line = l.items[n]
			if n < len(l.roles) && l.roles[n] != "" {
				role = l.roles[n]
			}
			if n == l.sel && focused {
				role = look.DialogListSelected
			}
		}
		marker := " "
		if n == l.sel && n < len(l.items) {
			marker = string(c.glyphs.Play)
		}
		c.field(x, y+i, w, marker+line, role)
	}
}

func (l *listBox) key(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyUp:
		if l.sel == 0 {
			return false
		}
		l.sel--
	case tcell.KeyDown:
		if l.sel >= len(l.items)-1 {
			return false
		}
		l.sel++
	case tcell.KeyPgUp:
		l.sel -= l.rows
	case tcell.KeyPgDn:
		l.sel += l.rows
	case tcell.KeyHome:
		l.sel = 0
	case tcell.KeyEnd:
		l.sel = len(l.items) - 1
	case tcell.KeyEnter:
		if l.enter == nil || len(l.items) == 0 {
			return false
		}
		l.enter()
		return true
	default:
		return false
	}
	l.clamp()
	return true
}

func (l *listBox) click(_, dy int) bool {
	if l.top+dy < len(l.items) {
		l.sel = l.top + dy
	}
	return true
}

type dialogButton struct {
	label  string
	action func() // nil just closes
	keep   bool   // the dialog stays open
}

// dialog is a modal window with widgets and a row of buttons.
type dialog struct {
	title   string
	width   int
	error   bool
	warning bool
	items   []widget
	buttons []dialogButton
	def     int
	focus   int // index into items; len(items)+n is button n
	cancel  func()
	refresh func() // updates the content before each draw
	zoomed  bool
	zoom    bool // may be zoomed

	ui      *UI
	x, y, w int
	rows    []int // screen row of each item
	btnAt   []int // screen column of each button
	btnRow  int
}

func (d *dialog) focusables() []int {
	var f []int
	for i, w := range d.items {
		if w.focusable() {
			f = append(f, i)
		}
	}
	for i := range d.buttons {
		f = append(f, len(d.items)+i)
	}
	return f
}

// initFocus selects the first widget, or the default button.
func (d *dialog) initFocus() {
	d.focus = len(d.items) + d.def
	for i, w := range d.items {
		if w.focusable() {
			d.focus = i
			return
		}
	}
}

func (d *dialog) move(by int) {
	f := d.focusables()
	if len(f) == 0 {
		return
	}
	i := slices.Index(f, d.focus)
	d.focus = f[(i+by+len(f))%len(f)]
}

func (d *dialog) press(n int) {
	if n < 0 || n >= len(d.buttons) {
		return
	}
	b := d.buttons[n]
	if !b.keep {
		d.ui.closeDialog(d)
	}
	if b.action != nil {
		b.action()
	}
}

func (d *dialog) escape() {
	d.ui.closeDialog(d)
	if d.cancel != nil {
		d.cancel()
	}
}

func (d *dialog) focused() widget {
	if d.focus >= 0 && d.focus < len(d.items) {
		return d.items[d.focus]
	}
	return nil
}

func (d *dialog) hotkey(r rune) bool {
	for i, b := range d.buttons {
		if _, at, k := hotkey(b.label); at >= 0 && k == unicode.ToLower(r) {
			d.press(i)
			return true
		}
	}
	return false
}

func (d *dialog) key(ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEsc:
		d.escape()
		return
	case tcell.KeyTab:
		d.move(1)
		return
	case tcell.KeyBacktab:
		d.move(-1)
		return
	case tcell.KeyF5:
		if d.zoom && ev.Modifiers()&tcell.ModCtrl != 0 {
			d.zoomed = !d.zoomed
			return
		}
	}
	w := d.focused()
	if w != nil && w.key(ev) {
		return
	}
	onButton := d.focus >= len(d.items)
	switch ev.Key() {
	case tcell.KeyEnter:
		if onButton {
			d.press(d.focus - len(d.items))
		} else {
			d.press(d.def)
		}
	case tcell.KeyUp:
		d.move(-1)
	case tcell.KeyDown:
		d.move(1)
	case tcell.KeyLeft:
		if onButton {
			d.move(-1)
		}
	case tcell.KeyRight:
		if onButton {
			d.move(1)
		}
	case tcell.KeyRune:
		_, typing := w.(*inputField)
		if !typing || ev.Modifiers()&tcell.ModAlt != 0 {
			d.hotkey(ev.Rune())
		}
	}
}

func (d *dialog) roles() (body, frame, title look.Role) {
	switch {
	case d.warning:
		return look.DialogError, look.DialogError, look.DialogWarningTitle
	case d.error:
		return look.DialogError, look.DialogError, look.DialogError
	default:
		return look.Dialog, look.DialogFrame, look.DialogTitle
	}
}

func buttonWidth(label string) int {
	plain, _, _ := hotkey(label)
	return textWidth(plain) + 4
}

func (d *dialog) draw(c *canvas, focused bool) {
	if d.refresh != nil {
		d.refresh()
	}
	body, frame, title := d.roles()
	need := 0
	for _, b := range d.buttons {
		need += buttonWidth(b.label) + 2
	}
	w := min(max(d.width, need+4, textWidth(d.title)+8), c.w-2)
	height := 0
	for _, it := range d.items {
		height += it.height()
	}
	h := height + 3
	if len(d.buttons) > 0 {
		h += 3
	}
	x, y := (c.w-w)/2, max(1, (c.h-h)/2)
	if d.zoomed {
		// The list takes the extra rows for this frame only.
		for _, it := range d.items {
			if l, ok := it.(*listBox); ok {
				rows := l.rows
				l.rows += c.h - h
				defer func() { l.rows = rows }()
				h = c.h
				break
			}
		}
		x, y, w = 0, 0, c.w
	}
	d.x, d.y, d.w = x, y, w

	c.fill(x, y, w, h, ' ', body)
	c.frame(x, y, w, h, true, frame)
	t := " " + d.title + " "
	c.text(x+max(1, (w-textWidth(t))/2), y, w-2, t, title)
	if !d.zoomed {
		c.shadow(x, y, w, h)
	}

	row := y + 2
	d.rows = d.rows[:0]
	for i, it := range d.items {
		d.rows = append(d.rows, row)
		if tb, ok := it.(*textBlock); ok && tb.role == "" {
			for n, line := range tb.lines {
				c.text(x+2, row+n, w-4, line, body)
			}
		} else {
			it.draw(c, x+2, row, w-4, focused && d.focus == i)
		}
		row += it.height()
	}
	d.btnAt = d.btnAt[:0]
	if len(d.buttons) == 0 {
		return
	}
	d.btnRow = row + 1
	col := x + max(2, (w-need+2)/2)
	for i, b := range d.buttons {
		role := look.Button
		switch {
		case focused && d.focus == len(d.items)+i:
			role = look.ButtonFocused
		case i == d.def:
			role = look.ButtonDefault
		}
		bw := buttonWidth(b.label)
		c.fill(col, d.btnRow, bw, 1, ' ', role)
		c.text(col, d.btnRow, 1, "[", role)
		c.label(col+2, d.btnRow, b.label, role, role)
		c.text(col+bw-1, d.btnRow, 1, "]", role)
		if _, at, k := hotkey(b.label); at >= 0 && k != 0 && role == look.Button {
			plain := []rune(strings.ReplaceAll(b.label, "~", ""))
			c.screen.SetContent(col+2+at, d.btnRow, plain[at], nil, c.style(role).Underline(true))
		}
		c.set(col+bw, d.btnRow, c.glyphs.ShadowLower, look.ButtonShadow)
		for dx := 1; dx <= bw; dx++ {
			c.set(col+dx, d.btnRow+1, c.glyphs.ShadowUpper, look.ButtonShadow)
		}
		d.btnAt = append(d.btnAt, col)
		col += bw + 3
	}
}

// click handles a mouse press inside the screen; outside the dialog nothing happens.
func (d *dialog) click(x, y int) {
	if len(d.btnAt) > 0 && y == d.btnRow {
		for i, col := range d.btnAt {
			if x >= col && x < col+buttonWidth(d.buttons[i].label) {
				d.press(i)
				return
			}
		}
	}
	for i, row := range d.rows {
		it := d.items[i]
		if y >= row && y < row+it.height() && x >= d.x+2 && x < d.x+d.w-2 {
			if it.focusable() {
				d.focus = i
				it.click(x-d.x-2, y-row)
			}
			return
		}
	}
}
