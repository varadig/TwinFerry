// Package tui draws every screen of TwinFerry on a character grid (docs/STYLE.md).
// All state belongs to the UI loop; background work hands results back with post.
package tui

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/look"
	"github.com/varadig/TwinFerry/internal/transfer"
	"github.com/varadig/TwinFerry/internal/vfs"
)

// Options is what the screens need from the program.
type Options struct {
	Dirs     appdirs.Dirs
	Store    *config.Store
	Sites    []config.Site
	Settings config.Settings
	Log      *slog.Logger
	HostKeys *conn.HostKeys
	Host     *Host // nil in a terminal
}

// Host is a window that shows the grid instead of a terminal.
type Host struct {
	Screen tcell.Screen
	// Drops delivers files dropped from the operating system.
	Drops <-chan Drop
	// CloseRequests asks to quit, as the window's close button does.
	CloseRequests <-chan struct{}
}

// Drop is a set of local files dropped on a cell.
type Drop struct {
	X, Y  int
	Paths []string
}

// UI is the whole interface: two panes, menus, dialogs and the queue.
type UI struct {
	opts  Options
	ctx   context.Context
	stop  context.CancelFunc
	tasks chan func()
	quit  func()
	queue *transfer.Queue
	theme *look.Theme
	ascii bool
	mono  bool
	now   func() time.Time

	panes    [2]*pane
	active   int
	local    *session
	sessions []*session
	dialogs  []*dialog
	menu     menuState
	jobs     []*jobView
	starting int // transfers being prepared

	esc      bool // Esc was pressed; a digit now means an F-key
	note     string
	noteTill time.Time

	w, h      int
	dragPane  int // pane a mouse button went down in, or -1
	clipboard []byte
	// keychain tracks writes that must finish before the program exits.
	keychain sync.WaitGroup
	title    string
}

// New builds the interface. ctx bounds every background operation.
func New(ctx context.Context, opts Options) *UI {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	u := &UI{opts: opts, tasks: make(chan func(), 64), quit: func() {}, now: time.Now, dragPane: -1}
	u.ctx, u.stop = context.WithCancel(ctx)
	u.mono = os.Getenv("NO_COLOR") != ""
	u.applyLook()

	t := opts.Settings.Transfer
	u.queue = transfer.NewQueue(u.ctx, transfer.Config{
		Parallelism: t.Parallelism, PerHost: t.PerHostLimit, MemoryCapMiB: t.RelayMemoryCapMiB,
		Log: opts.Log, Resolve: u.resolveConflict,
	})
	go u.watchQueue(u.queue.Events())

	u.local = &session{fs: vfs.NewLocal(), label: "Local"}
	u.panes = [2]*pane{newPane(opts.Settings.UI.Left), newPane(opts.Settings.UI.Right)}
	for _, p := range u.panes {
		p.sess = u.local
	}
	return u
}

// Start loads the first directories.
func (u *UI) Start(left, right string) {
	u.load(u.panes[0], u.local, left, "")
	u.load(u.panes[1], u.local, right, "")
}

// Close stops all background work and disconnects.
func (u *UI) Close() {
	u.stop()
	u.queue.Close()
	u.keychain.Wait()
	for _, s := range u.sessions {
		_ = s.fs.Close()
		_ = s.conn.Close()
	}
	u.saveSettings()
}

// post runs f on the UI loop. Only background goroutines may call it.
func (u *UI) post(f func()) {
	select {
	case u.tasks <- f:
	case <-u.ctx.Done():
	}
}

func (u *UI) applyLook() {
	name := u.opts.Settings.UI.Theme
	if u.mono {
		name = look.Mono
	}
	theme, err := look.Load(name, filepath.Join(u.opts.Dirs.Root, "themes"))
	if err != nil {
		u.opts.Log.Error("theme rejected", "theme", name, "error", err)
		theme = look.MustClassic()
	}
	u.theme = theme
	switch u.opts.Settings.UI.Glyphs {
	case "ascii":
		u.ascii = true
	case "unicode":
		u.ascii = false
	default:
		// A window draws its own glyphs, whatever the locale says.
		u.ascii = u.opts.Host == nil && !utf8Terminal()
	}
}

func utf8Terminal() bool {
	// Windows terminals are driven through the Unicode console API.
	if runtime.GOOS == "windows" {
		return true
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToUpper(os.Getenv(name)); v != "" {
			return strings.Contains(v, "UTF-8") || strings.Contains(v, "UTF8")
		}
	}
	return false
}

func (u *UI) saveSettings() {
	if u.opts.Store == nil {
		return
	}
	s := u.opts.Settings
	for i, target := range []*config.PaneSettings{&s.UI.Left, &s.UI.Right} {
		target.View, target.SortColumn, target.SortDescending = u.panes[i].view, u.panes[i].sort, u.panes[i].desc
	}
	if err := u.opts.Store.SaveSettings(s); err != nil {
		u.opts.Log.Error("save settings", "error", err)
	}
}

func (u *UI) pane() *pane  { return u.panes[u.active] }
func (u *UI) other() *pane { return u.panes[1-u.active] }

// load reads a directory in the background. The pane keeps its old content
// when that fails.
func (u *UI) load(p *pane, sess *session, dir, focus string) {
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(u.ctx)
	p.cancel = cancel
	p.gen++
	gen := p.gen
	p.loading = true
	p.rename = nil
	sameDir := sess == p.sess && dir == p.dir
	previous := p.sess
	p.sess = sess
	shown := p.dir
	if !sameDir {
		p.dir = dir
	}

	go func() {
		defer cancel()
		resolved, entries, err := readDir(ctx, sess, dir)
		u.post(func() {
			if p.gen != gen {
				return
			}
			p.loading = false
			if err != nil {
				p.sess, p.dir = previous, shown
				if previous == sess {
					sess.down = sess.remote() && errors.Is(err, conn.ErrNotReachable)
				}
				var key *conn.HostKeyError
				switch {
				case errors.As(err, &key) && key.Changed:
					u.opts.Log.Error("cannot read directory", "error", err)
					u.changedKeyDialog(key, func() { u.load(p, sess, dir, focus) })
				case !errors.Is(err, context.Canceled):
					u.showError("Cannot read directory", err)
				}
				return
			}
			sess.down = false
			if !sameDir {
				p.marks, p.cursor, p.top = map[string]bool{}, 0, 0
				p.filter = ""
				p.sizes = map[string]int64{}
			}
			p.dir, p.all = resolved, entries
			p.sizing = map[string]bool{}
			slices.SortStableFunc(p.all, p.compare)
			p.applyFilter()
			for name := range p.marks {
				if !slices.ContainsFunc(entries, func(e vfs.Entry) bool { return e.Name == name }) {
					delete(p.marks, name)
				}
			}
			p.focus(focus)
		})
	}()
}

// readDir resolves dir against the session's start directory and lists it.
func readDir(ctx context.Context, sess *session, dir string) (string, []vfs.Entry, error) {
	f := sess.fs
	if !isAbs(f, dir) {
		base := sess.site.InitialDir
		if !isAbs(f, base) {
			home, err := f.Home(ctx)
			if err != nil {
				return "", nil, err
			}
			base = f.Join(home, base)
		}
		dir = f.Join(base, dir)
	}
	dir = f.Join(dir)
	entries, err := f.List(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	if !isRoot(f, dir) {
		up := vfs.Entry{Name: parentName, IsDir: true}
		if e, err := f.Stat(ctx, dir); err == nil {
			up.ModTime = e.ModTime
		}
		entries = append(entries, up)
	}
	return dir, entries, nil
}

func (u *UI) reload(p *pane) {
	focus := ""
	if e, ok := p.current(); ok {
		focus = e.Name
	}
	u.load(p, p.sess, p.dir, focus)
}

// reloadShowing refreshes every pane that shows one of the file systems.
func (u *UI) reloadShowing(systems ...vfs.FS) {
	for _, p := range u.panes {
		if !p.loading && slices.ContainsFunc(systems, func(f vfs.FS) bool { return f.ID() == p.sess.fs.ID() }) {
			u.reload(p)
		}
	}
}

func (u *UI) openSite(p *pane, site config.Site, dir string) {
	c := conn.New(conn.Options{
		Host: site.Host, Port: site.Port, User: site.User, Auth: site.Auth, KeyPath: site.KeyPath, SiteID: site.ID,
		HostKeys: u.opts.HostKeys, Prompter: prompter{u}, Secrets: u.opts.Store.Secrets(), Log: u.opts.Log,
	})
	for _, s := range u.sessions {
		if s.fs.ID() == c.ID() && s.site.ID == site.ID {
			u.load(p, s, dir, "")
			return
		}
	}
	label := site.Name
	if label == "" {
		label = site.Host
	}
	s := &session{fs: vfs.NewSFTP(c, c.ID()), conn: c, site: site, label: label}
	u.sessions = append(u.sessions, s)
	u.load(p, s, dir, "")
}

// disconnect returns the pane to this machine and closes the connection when
// nothing else uses it.
func (u *UI) disconnect(p *pane) {
	s := p.sess
	if !s.remote() {
		return
	}
	u.load(p, u.local, u.homeDir(), "")
	used := slices.ContainsFunc(u.panes[:], func(o *pane) bool { return o.sess == s })
	busy := slices.ContainsFunc(u.jobs, func(j *jobView) bool {
		return !j.finished && (j.job.Src.ID() == s.fs.ID() || j.job.Dst.ID() == s.fs.ID())
	})
	if used || busy {
		return
	}
	u.sessions = slices.DeleteFunc(u.sessions, func(o *session) bool { return o == s })
	go func() {
		_ = s.fs.Close()
		_ = s.conn.Close()
	}()
}

func (u *UI) homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return home
}

// notify shows a short message in the queue line.
func (u *UI) notify(msg string) {
	u.note, u.noteTill = msg, u.now().Add(5*time.Second)
}

func (u *UI) push(d *dialog) {
	d.ui = u
	d.initFocus()
	u.menu.open = false
	u.dialogs = append(u.dialogs, d)
}

// pushFocused opens a dialog with a button rather than a widget focused.
func (u *UI) pushFocused(d *dialog, button int) {
	u.push(d)
	d.focus = len(d.items) + button
}

func (u *UI) closeDialog(d *dialog) {
	u.dialogs = slices.DeleteFunc(u.dialogs, func(o *dialog) bool { return o == d })
}

func (u *UI) topDialog() *dialog {
	if len(u.dialogs) == 0 {
		return nil
	}
	return u.dialogs[len(u.dialogs)-1]
}

// Draw paints the whole screen.
func (u *UI) Draw(screen tcell.Screen) {
	w, h := screen.Size()
	u.w, u.h = w, h
	g := look.Unicode
	if u.ascii {
		g = look.ASCII
	}
	c := &canvas{screen: screen, theme: u.theme, glyphs: g, truecolor: screen.Colors() > 256, w: w, h: h}
	screen.HideCursor()
	if u.opts.Host != nil {
		p := u.pane()
		title := "TwinFerry – " + p.dir
		if p.sess.remote() {
			title = "TwinFerry – " + p.sess.label + ":" + p.dir
		}
		if title != u.title {
			u.title = title
			screen.SetTitle(printable(title))
		}
	}

	if w < look.MinWidth || h < look.MinHeight {
		c.fill(0, 0, w, h, ' ', look.Desktop)
		c.text(0, 0, w, "Terminal too small: need 80x24", look.Desktop)
		return
	}
	c.fill(0, 0, w, h, g.Fill, look.Desktop)
	iso := u.opts.Settings.UI.ISODate
	left := (w + 1) / 2
	u.panes[0].draw(c, 0, 1, left, h-3, u.active == 0, iso)
	u.panes[1].draw(c, left, 1, w-left, h-3, u.active == 1, iso)
	u.drawQueueLine(c, h-2)
	u.drawKeybar(c, h-1)
	u.drawMenu(c)
	for i, d := range u.dialogs {
		if i == len(u.dialogs)-1 {
			screen.HideCursor()
		}
		d.draw(c, i == len(u.dialogs)-1)
	}
}
