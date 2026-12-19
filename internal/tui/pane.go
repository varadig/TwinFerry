package tui

import (
	"context"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/look"
	"github.com/varadig/TwinFerry/internal/vfs"
)

const parentName = ".."

// View modes and sort columns, as stored in the settings.
const (
	viewBrief    = "brief"
	viewFull     = "full"
	viewDetailed = "detailed"

	sortName = "name"
	sortExt  = "ext"
	sortSize = "size"
	sortDate = "date"
)

// session is one place a pane can show: this machine or a connected site.
type session struct {
	fs    vfs.FS
	conn  *conn.Conn // nil for this machine
	site  config.Site
	label string
	down  bool
}

func (s *session) remote() bool { return s.conn != nil }

type pane struct {
	sess *session
	dir  string
	all  []vfs.Entry // sorted; starts with ".." below a root
	// entries are the rows shown: all of them, or those matching filter. Only
	// they can be operated on, so nothing hidden is copied or deleted.
	entries []vfs.Entry
	filter  string

	cursor, top int
	marks       map[string]bool
	sizes       map[string]int64 // computed directory sizes
	sizing      map[string]bool

	view, sort string
	desc       bool

	loading bool
	gen     int
	cancel  context.CancelFunc
	rename  *inputField

	// Geometry of the last draw.
	x, y, w, h int
	rows, cols int
}

func newPane(s config.PaneSettings) *pane {
	p := &pane{view: s.View, sort: s.SortColumn, desc: s.SortDescending, marks: map[string]bool{}, rows: 1, cols: 1}
	if p.view != viewBrief && p.view != viewDetailed {
		p.view = viewFull
	}
	if p.sort != sortExt && p.sort != sortSize && p.sort != sortDate {
		p.sort = sortName
	}
	return p
}

func isRoot(f vfs.FS, dir string) bool {
	if f.Kind() == vfs.Local {
		return filepath.Dir(dir) == dir
	}
	return dir == "/"
}

func parentOf(f vfs.FS, dir string) string {
	if f.Kind() == vfs.Local {
		return filepath.Dir(dir)
	}
	return path.Dir(dir)
}

func isAbs(f vfs.FS, p string) bool {
	if f.Kind() == vfs.Local {
		return filepath.IsAbs(p)
	}
	return path.IsAbs(p)
}

func (p *pane) current() (vfs.Entry, bool) {
	if p.cursor < 0 || p.cursor >= len(p.entries) {
		return vfs.Entry{}, false
	}
	return p.entries[p.cursor], true
}

func (p *pane) pathOf(name string) string { return p.sess.fs.Join(p.dir, name) }

// selection returns the marked entries, or else the one under the cursor.
func (p *pane) selection() []vfs.Entry {
	var sel []vfs.Entry
	for _, e := range p.entries {
		if p.marks[e.Name] {
			sel = append(sel, e)
		}
	}
	if len(sel) == 0 {
		if e, ok := p.current(); ok && e.Name != parentName {
			sel = []vfs.Entry{e}
		}
	}
	return sel
}

func (p *pane) focus(name string) {
	for i, e := range p.entries {
		if e.Name == name {
			p.cursor = i
			return
		}
	}
	p.cursor = max(0, min(p.cursor, len(p.entries)-1))
}

func (p *pane) resort() {
	name := ""
	if e, ok := p.current(); ok {
		name = e.Name
	}
	slices.SortStableFunc(p.all, p.compare)
	p.applyFilter()
	p.focus(name)
}

// matches finds the filter anywhere in a name, ignoring case; with "*" or "?"
// it is a mask for the start of the name.
func matches(name, filter string) bool {
	name, filter = strings.ToLower(name), strings.ToLower(filter)
	if !strings.ContainsAny(filter, "*?") {
		return strings.Contains(name, filter)
	}
	ok, err := path.Match(filter+"*", name)
	return ok && err == nil
}

func (p *pane) applyFilter() {
	if p.filter == "" {
		p.entries = p.all
		return
	}
	shown := make([]vfs.Entry, 0, len(p.all))
	for _, e := range p.all {
		if e.Name == parentName || matches(e.Name, p.filter) {
			shown = append(shown, e)
		}
	}
	p.entries = shown
}

// setFilter narrows the list and keeps the cursor on a matching name.
func (p *pane) setFilter(filter string) {
	name := ""
	if e, ok := p.current(); ok {
		name = e.Name
	}
	p.filter = filter
	p.applyFilter()
	if name != parentName && slices.ContainsFunc(p.entries, func(e vfs.Entry) bool { return e.Name == name }) {
		p.focus(name)
		return
	}
	p.cursor = 0
	if len(p.entries) > 1 && p.entries[0].Name == parentName {
		p.cursor = 1
	}
}

func (p *pane) compare(a, b vfs.Entry) int {
	switch {
	case a.Name == parentName:
		return -1
	case b.Name == parentName:
		return 1
	case a.IsDir != b.IsDir:
		if a.IsDir {
			return -1
		}
		return 1
	}
	n := 0
	switch p.sort {
	case sortExt:
		n = strings.Compare(strings.ToLower(extension(a.Name)), strings.ToLower(extension(b.Name)))
	case sortSize:
		n = int(min(1, max(-1, p.sizeOf(a)-p.sizeOf(b))))
	case sortDate:
		n = a.ModTime.Compare(b.ModTime)
	}
	if n == 0 {
		n = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	}
	if n == 0 {
		n = strings.Compare(a.Name, b.Name)
	}
	if p.desc {
		n = -n
	}
	return n
}

func (p *pane) sizeOf(e vfs.Entry) int64 {
	if e.IsDir {
		return p.sizes[e.Name]
	}
	return e.Size
}

// summary counts the marked entries.
func (p *pane) summary() (int, int64) {
	var n int
	var size int64
	for _, e := range p.entries {
		if p.marks[e.Name] {
			n++
			size += p.sizeOf(e)
		}
	}
	return n, size
}

func (p *pane) toggle(name string) {
	if name == parentName {
		return
	}
	if p.marks[name] {
		delete(p.marks, name)
	} else {
		p.marks[name] = true
	}
}

// markMask marks or unmarks files matching any of the ";" separated masks.
func (p *pane) markMask(masks string, on bool) {
	for _, e := range p.entries {
		if e.IsDir {
			continue
		}
		for _, m := range strings.FieldsFunc(masks, func(r rune) bool { return r == ';' || r == ',' }) {
			m = strings.ToLower(strings.TrimSpace(m))
			// "*.*" means everything, as in DOS.
			if ok, err := path.Match(m, strings.ToLower(e.Name)); m == "*.*" || (err == nil && ok) {
				if on {
					p.marks[e.Name] = true
				} else {
					delete(p.marks, e.Name)
				}
				break
			}
		}
	}
}

func (p *pane) invert() {
	for _, e := range p.entries {
		if !e.IsDir {
			p.toggle(e.Name)
		}
	}
}

func (p *pane) moveCursor(by int) {
	p.cursor = max(0, min(p.cursor+by, len(p.entries)-1))
}

func (p *pane) scroll() {
	visible := p.rows * p.cols
	p.cursor = max(0, min(p.cursor, len(p.entries)-1))
	p.top = min(p.top, p.cursor)
	p.top = max(p.top, p.cursor-visible+1)
	p.top = max(0, min(p.top, len(p.entries)-visible))
}

// indexAt returns the entry under a screen position.
func (p *pane) indexAt(x, y int) (int, bool) {
	row, col := y-p.y-2, 0
	if row < 0 || row >= p.rows || x <= p.x || x >= p.x+p.w-1 {
		return 0, false
	}
	if p.view == viewBrief {
		col = min(p.cols-1, (x-p.x-1)*p.cols/(p.w-2))
	}
	i := p.top + col*p.rows + row
	return i, i < len(p.entries)
}

type column struct {
	title, sort string
	width       int
}

func (p *pane) columns(inner int, iso bool) []column {
	date := 8
	if iso {
		date = 10
	}
	var cols []column
	switch p.view {
	case viewBrief:
		w := (inner - 2) / 3
		return []column{
			{"Name", sortName, inner - 2 - 2*w},
			{"Name", sortName, w},
			{"Name", sortName, w},
		}
	case viewDetailed:
		cols = []column{{"Size", sortSize, look.SizeColumn}, {"Date", sortDate, date}, {"Time", "", look.TimeColumn}, {"Perm", "", look.PermColumn}}
	default:
		cols = []column{{"Size", sortSize, look.SizeColumn}, {"Date", sortDate, date}, {"Time", "", look.TimeColumn}}
	}
	name := inner
	for _, c := range cols {
		name -= c.width + 1
	}
	return append([]column{{"Name", sortName, name}}, cols...)
}

func permText(m fs.FileMode) string {
	return m.Perm().String()[1:]
}

func isHidden(name string) bool { return name != parentName && strings.HasPrefix(name, ".") }

// entryRole picks the colour of a file row.
func (p *pane) entryRole(c *canvas, e vfs.Entry, cursor bool) look.Role {
	marked := p.marks[e.Name]
	switch {
	case cursor && marked:
		return look.PanelCursorSelected
	case cursor:
		return look.PanelCursor
	case marked:
		return look.PanelSelected
	case e.IsDir:
		return look.PanelDir
	case e.IsLink:
		return look.PanelLink
	case isHidden(e.Name):
		return look.PanelHidden
	}
	executable := p.sess.remote() && e.Mode&0o111 != 0
	if role := c.theme.GroupRole(e.Name, executable); role != "" {
		return role
	}
	return look.Panel
}

func (p *pane) sizeText(c *canvas, e vfs.Entry, width int) (string, bool) {
	switch {
	case e.Name == parentName:
		return "UP--DIR", false
	case p.sizing[e.Name]:
		return "  " + string(c.glyphs.Ellipsis), false
	case e.IsDir:
		if n, ok := p.sizes[e.Name]; ok {
			return columnSize(n, width), true
		}
		return "SUB-DIR", false
	default:
		return columnSize(e.Size, width), true
	}
}

func displayName(c *canvas, e vfs.Entry, width int) string {
	if e.IsLink {
		return fitName(e.Name, width-1, c.glyphs.Ellipsis) + string(c.glyphs.Link)
	}
	return fitName(e.Name, width, c.glyphs.Ellipsis)
}

func (p *pane) draw(c *canvas, x, y, w, h int, active, iso bool) {
	p.x, p.y, p.w, p.h = x, y, w, h
	inner := w - 2
	cols := p.columns(inner, iso)
	p.rows = max(1, h-5)
	p.cols = 1
	if p.view == viewBrief {
		p.cols = len(cols)
	}
	p.scroll()

	c.fill(x, y, w, h, ' ', look.Panel)
	c.frame(x, y, w, h, true, look.PanelFrame)
	p.drawTitle(c, x, y, w, active)

	// Header, column separators and the line above the status.
	sep := y + h - 3
	c.set(x, sep, c.glyphs.SepLeft, look.PanelFrame)
	c.set(x+w-1, sep, c.glyphs.SepRight, look.PanelFrame)
	for i := 1; i < w-1; i++ {
		c.set(x+i, sep, c.glyphs.Line, look.PanelFrame)
	}
	starts := make([]int, len(cols))
	col := x + 1
	for i, cl := range cols {
		starts[i] = col
		title := cl.title
		pad := (cl.width - textWidth(title) + 1) / 2
		if i == 0 {
			pad = (cl.width - textWidth(title) - 1) / 2
		}
		// The default order needs no indicator.
		if cl.sort == p.sort && (p.sort != sortName || p.desc) && (p.view != viewBrief || i == 0) {
			mark := c.glyphs.SortAsc
			if p.desc {
				mark = c.glyphs.SortDesc
			}
			title += string(mark)
		}
		c.text(col+max(0, pad), y+1, cl.width, title, look.PanelHeader)
		col += cl.width
		if i < len(cols)-1 {
			for row := y + 1; row < sep; row++ {
				c.set(col, row, c.glyphs.Column, look.PanelFrame)
			}
			c.set(col, sep, c.glyphs.SepJoin, look.PanelFrame)
			col++
		}
	}

	if p.loading {
		msg := "Reading directory" + string(c.glyphs.Ellipsis)
		c.text(x+max(1, (w-textWidth(msg))/2), y+2+p.rows/2, inner, msg, look.PanelLoading)
	} else {
		p.drawRows(c, cols, starts, active, iso)
	}
	p.drawStatus(c, x+1, y+h-2, inner, iso)

	var notes []string
	if p.filter != "" {
		found := len(p.entries)
		if found > 0 && p.entries[0].Name == parentName {
			found--
		}
		notes = append(notes, "Filter: "+p.filter+" ("+grouped(int64(found))+")")
	}
	if n, size := p.summary(); n > 0 {
		noun := "files"
		if n == 1 {
			noun = "file"
		}
		notes = append(notes, grouped(int64(n))+" "+noun+", "+unitSize(size)+" selected")
	}
	if len(notes) > 0 {
		c.text(x+2, y+h-1, w-4, " "+strings.Join(notes, " | ")+" ", look.PanelSummary)
	}
}

func (p *pane) drawTitle(c *canvas, x, y, w int, active bool) {
	if p.sess == nil {
		return
	}
	badge, badgeRole := "", look.Role("")
	title := p.dir
	if p.sess.remote() {
		badge, badgeRole = " SFTP ", look.BadgeOK
		switch {
		case p.loading:
			badgeRole = look.BadgeBusy
		case p.sess.down:
			badge, badgeRole = " OFF ", look.BadgeDown
		}
		title = p.sess.label + ":" + p.dir
	}
	room := w - 4 - textWidth(badge)
	title = " " + shortenPath(title, room-2, c.glyphs.Ellipsis) + " "
	total := textWidth(badge) + textWidth(title)
	start := x + 1 + max(0, (w-2-total)/2)
	if total > w-6 {
		start = x + 2
	}
	role := look.PanelTitle
	if active {
		role = look.PanelTitleActive
	}
	if badge != "" {
		start += c.text(start, y, w-2, badge, badgeRole)
	}
	c.text(start, y, x+w-1-start, title, role)
}

func (p *pane) drawRows(c *canvas, cols []column, starts []int, active, iso bool) {
	for i := p.top; i < len(p.entries) && i < p.top+p.rows*p.cols; i++ {
		e := p.entries[i]
		at := i - p.top
		row, col := p.y+2+at%p.rows, at/p.rows
		cursor := active && i == p.cursor
		role := p.entryRole(c, e, cursor)

		if p.view == viewBrief {
			c.field(starts[col], row, cols[col].width, displayName(c, e, cols[col].width), role)
			if cursor && p.rename != nil {
				p.rename.draw(c, starts[col], row, cols[col].width, true)
			}
			continue
		}
		c.field(starts[0], row, cols[0].width, displayName(c, e, cols[0].width), role)
		for n := 1; n < len(cols); n++ {
			width := cols[n].width
			if cursor {
				c.set(starts[n]-1, row, c.glyphs.Column, role)
			}
			switch cols[n].title {
			case "Size":
				s, right := p.sizeText(c, e, width)
				if right {
					c.right(starts[n], row, width, s, role)
				} else {
					c.field(starts[n], row, width, s, role)
				}
			case "Date":
				c.field(starts[n], row, width, dateText(e.ModTime, iso), role)
			case "Time":
				c.field(starts[n], row, width, timeText(e.ModTime), role)
			case "Perm":
				perm := ""
				if e.Name != parentName {
					perm = permText(e.Mode)
				}
				c.field(starts[n], row, width, perm, role)
			}
		}
		if cursor && p.rename != nil {
			p.rename.draw(c, starts[0], row, cols[0].width, true)
		}
	}
}

func (p *pane) drawStatus(c *canvas, x, y, width int, iso bool) {
	e, ok := p.current()
	if !ok || p.loading {
		return
	}
	date := dateText(e.ModTime, iso)
	tailText := "  " + date + " " + timeText(e.ModTime)
	first := width - 2 - textWidth(date) - 1 - look.TimeColumn - 3
	size, _ := p.sizeText(c, e, look.SizeColumn)
	name := e.Name
	if e.IsLink && e.LinkTarget != "" {
		name += " " + string(c.glyphs.Link) + " " + e.LinkTarget
	}
	name = fitName(name, first-textWidth(size)-1, c.glyphs.Ellipsis)
	gap := max(1, first-textWidth(name)-textWidth(size))
	c.text(x, y, width, name+strings.Repeat(" ", gap)+size+tailText, look.PanelStatus)
}
