package tui

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/look"
	"github.com/varadig/TwinFerry/internal/testutil"
	"github.com/varadig/TwinFerry/internal/transfer"
	"github.com/varadig/TwinFerry/internal/vfs"
)

var update = flag.Bool("update", false, "rewrite golden files")

type harness struct {
	t      *testing.T
	u      *UI
	screen tcell.SimulationScreen
	quit   bool
	left   string
	right  string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("NO_COLOR", "")
	keyring.MockInit()

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	screen.SetSize(80, 25)

	dirs := appdirs.Dirs{Root: t.TempDir()}
	if err := dirs.Ensure(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	u := New(context.Background(), Options{
		Dirs: dirs, Store: config.New(dirs), Settings: config.DefaultSettings(), Log: log,
		HostKeys: conn.NewHostKeys(dirs.KnownHostsFile(), log),
	})
	h := &harness{t: t, u: u, screen: screen, left: t.TempDir(), right: t.TempDir()}
	u.quit = func() { h.quit = true }
	t.Cleanup(func() {
		u.Close()
		screen.Fini()
	})
	return h
}

func (h *harness) start() {
	h.t.Helper()
	h.u.Start(h.left, h.right)
	h.until("both panels", func() bool { return !h.u.panes[0].loading && !h.u.panes[1].loading })
}

// until runs posted work until cond holds.
func (h *harness) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		h.render()
		if cond() {
			return
		}
		select {
		case f := <-h.u.tasks:
			f()
		case <-time.After(5 * time.Millisecond):
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.render())
		}
	}
}

func (h *harness) render() string {
	h.u.Draw(h.screen)
	h.screen.Show()
	cells, w, height := h.screen.GetContents()
	var b strings.Builder
	for y := range height {
		for x := range w {
			if r := cells[y*w+x].Runes; len(r) > 0 {
				b.WriteString(string(r))
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (h *harness) sees(s string) {
	h.t.Helper()
	if out := h.render(); !strings.Contains(out, s) {
		h.t.Fatalf("screen lacks %q\n%s", s, out)
	}
}

func (h *harness) key(k tcell.Key, mods ...tcell.ModMask) {
	var m tcell.ModMask
	for _, mod := range mods {
		m |= mod
	}
	h.u.HandleKey(tcell.NewEventKey(k, 0, m))
}

func (h *harness) runes(s string) {
	for _, r := range s {
		h.u.HandleKey(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
}

func (h *harness) dialog(title string) {
	h.t.Helper()
	h.until("dialog "+title, func() bool { d := h.u.topDialog(); return d != nil && d.title == title })
}

func (h *harness) noDialog() {
	h.t.Helper()
	if d := h.u.topDialog(); d != nil {
		h.t.Fatalf("dialog %q still open\n%s", d.title, h.render())
	}
}

func (h *harness) put(dir, name, content string) string {
	h.t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) names(i int) []string {
	var names []string
	for _, e := range h.u.panes[i].entries {
		names = append(names, e.Name)
	}
	return names
}

func (h *harness) cursorOn(name string) {
	h.t.Helper()
	p := h.u.pane()
	p.focus(name)
	if e, ok := p.current(); !ok || e.Name != name {
		h.t.Fatalf("no entry %q in %v", name, h.names(h.u.active))
	}
}

func (h *harness) idle() {
	h.t.Helper()
	h.until("idle", func() bool {
		if h.u.starting > 0 {
			return false
		}
		for _, j := range h.u.jobs {
			if !j.finished {
				return false
			}
		}
		return !h.u.panes[0].loading && !h.u.panes[1].loading
	})
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return !errors.Is(err, fs.ErrNotExist)
}

func TestNavigationAndSelection(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "sub/inner.txt", "12345")
	h.put(h.left, "a.go", "a")
	h.put(h.left, "b.txt", "bb")
	h.start()

	if got := strings.Join(h.names(0), " "); got != ".. sub a.go b.txt" {
		t.Fatalf("names = %q", got)
	}
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)
	h.until("sub", func() bool { return !h.u.pane().loading && len(h.u.pane().entries) == 2 })
	h.sees("inner.txt")
	h.key(tcell.KeyBackspace2)
	h.until("parent", func() bool { return !h.u.pane().loading && len(h.u.pane().entries) == 4 })
	if e, _ := h.u.pane().current(); e.Name != "sub" {
		t.Fatalf("cursor on %q after going up", e.Name)
	}

	// Space on a directory marks it and computes its size.
	h.runes(" ")
	h.until("size", func() bool { return h.u.pane().sizes["sub"] == 5 })
	h.sees("1 file, 5 B selected")
	h.runes(" ")

	h.runes("+")
	h.dialog("Select")
	h.key(tcell.KeyCtrlU)
	h.runes("*.go")
	h.key(tcell.KeyEnter)
	h.noDialog()
	h.sees("1 file, 1 B selected")
	h.runes("*")
	h.sees("1 file, 2 B selected")
	h.key(tcell.KeyCtrlA)
	h.sees("2 files, 3 B selected")
	h.runes("-")
	h.dialog("Unselect")
	h.key(tcell.KeyEnter)
	if n, _ := h.u.pane().summary(); n != 0 {
		t.Fatalf("still %d marked", n)
	}

	h.key(tcell.KeyTab)
	if h.u.active != 1 {
		t.Fatal("tab did not switch panels")
	}
	h.key(tcell.KeyCtrlU)
	if h.u.panes[0].dir != h.right {
		t.Fatal("panels not swapped")
	}
	for _, view := range []rune{'1', '3', '2'} {
		h.u.HandleKey(tcell.NewEventKey(tcell.KeyRune, view, tcell.ModCtrl))
		h.render()
	}
	if h.u.pane().view != viewFull {
		t.Fatal("view mode")
	}
}

func TestMakeRenameDelete(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "old.txt", "x")
	h.put(h.left, "taken.txt", "y")
	h.start()

	h.key(tcell.KeyF7)
	h.dialog("Make directory")
	h.runes("fresh")
	h.key(tcell.KeyEnter)
	h.until("directory", func() bool {
		e, ok := h.u.pane().current()
		return ok && e.Name == "fresh" && !h.u.pane().loading
	})

	h.cursorOn("old.txt")
	h.key(tcell.KeyF2)
	h.key(tcell.KeyCtrlU)
	h.runes("taken.txt")
	h.key(tcell.KeyEnter)
	h.dialog("Cannot rename")
	h.key(tcell.KeyEsc)
	h.until("reload", func() bool { return !h.u.pane().loading })

	h.cursorOn("old.txt")
	h.key(tcell.KeyF2)
	h.key(tcell.KeyCtrlU)
	h.runes("new.txt")
	h.sees("new.txt")
	h.key(tcell.KeyEnter)
	h.until("rename", func() bool {
		e, ok := h.u.pane().current()
		return ok && e.Name == "new.txt" && !h.u.pane().loading
	})

	// Enter alone must not delete.
	h.key(tcell.KeyF8)
	h.dialog("Delete")
	h.key(tcell.KeyEnter)
	h.noDialog()
	if !exists(filepath.Join(h.left, "new.txt")) {
		t.Fatal("deleted by Enter")
	}
	h.key(tcell.KeyDelete)
	h.dialog("Delete")
	h.runes("d")
	h.until("deleted", func() bool { return h.u.topDialog() == nil && !h.u.pane().loading })
	if exists(filepath.Join(h.left, "new.txt")) {
		t.Fatal("not deleted")
	}
	// ".." is never a target.
	h.cursorOn(parentName)
	h.key(tcell.KeyF8)
	h.noDialog()
}

func TestCopyMoveAndConflicts(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "a.txt", "from left")
	h.put(h.left, "dir/b.txt", "deep")
	h.put(h.right, "a.txt", "old")
	h.start()

	h.key(tcell.KeyCtrlA)
	h.cursorOn("dir")
	h.u.pane().marks["dir"] = true
	h.key(tcell.KeyF5)
	h.dialog("Copy")
	h.sees("Local transfer")
	h.key(tcell.KeyEnter)
	h.dialog("File exists")
	// The focused button is Skip.
	h.key(tcell.KeyEnter)
	h.idle()
	h.noDialog()
	got, err := os.ReadFile(filepath.Join(h.right, "a.txt"))
	if err != nil || string(got) != "old" {
		t.Fatalf("a.txt = %q %v", got, err)
	}
	if !exists(filepath.Join(h.right, "dir", "b.txt")) {
		t.Fatal("directory not copied")
	}

	h.cursorOn("a.txt")
	h.key(tcell.KeyF5)
	h.dialog("Copy")
	h.key(tcell.KeyEnter)
	h.dialog("File exists")
	h.runes("o")
	h.idle()
	if got, _ := os.ReadFile(filepath.Join(h.right, "a.txt")); string(got) != "from left" {
		t.Fatalf("not overwritten: %q", got)
	}

	// F6 with a typed name renames while moving.
	h.cursorOn("a.txt")
	h.key(tcell.KeyF6)
	h.dialog("Move")
	h.runes("moved.txt")
	h.key(tcell.KeyEnter)
	h.idle()
	if exists(filepath.Join(h.left, "a.txt")) || !exists(filepath.Join(h.right, "moved.txt")) {
		t.Fatal("not moved")
	}
	h.until("panel refresh", func() bool { return len(h.u.panes[0].entries) == 2 })
}

func TestQueuedJobAndQueueWindow(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "a.txt", "data")
	h.start()
	h.cursorOn("a.txt")
	h.key(tcell.KeyF5)
	h.dialog("Copy")
	h.runes("\t\t\t\t\t")
	h.u.topDialog().press(1) // Queue
	h.until("queued job", func() bool { return len(h.u.jobs) == 1 })
	h.sees("a.txt")
	if exists(filepath.Join(h.right, "a.txt")) {
		t.Fatal("a queued job ran")
	}

	h.key(tcell.KeyF10)
	h.dialog("Quit")
	h.key(tcell.KeyEnter) // Cancel is focused.
	if h.quit {
		t.Fatal("quit despite a waiting job")
	}

	h.key(tcell.KeyCtrlQ)
	h.dialog("Transfer queue")
	h.sees("paused")
	h.u.HandleKey(tcell.NewEventKey(tcell.KeyF5, 0, tcell.ModCtrl))
	h.sees("Transfer queue")
	h.runes("p")
	h.idle()
	h.sees("1 ok 0 skip 0 fail")
	h.runes("l")
	h.runes("c")
	h.noDialog()
	if !exists(filepath.Join(h.right, "a.txt")) || len(h.u.jobs) != 0 {
		t.Fatal("job did not finish")
	}
	h.key(tcell.KeyF10)
	if !h.quit {
		t.Fatal("did not quit")
	}
}

func TestMenusHelpAndKeys(t *testing.T) {
	h := newHarness(t)
	h.start()

	h.key(tcell.KeyF1)
	h.dialog("Help")
	h.key(tcell.KeyEsc)

	// Esc then a digit stands for an F-key.
	h.key(tcell.KeyEsc)
	h.runes("7")
	h.dialog("Make directory")
	h.key(tcell.KeyEsc)
	h.u.HandleKey(tcell.NewEventKey(tcell.KeyRune, '1', tcell.ModAlt))
	h.dialog("Help")
	h.key(tcell.KeyEsc)

	h.key(tcell.KeyF9)
	h.sees("Change location")
	h.key(tcell.KeyRight)
	h.sees("Make directory")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyUp)
	h.runes("q")
	if !h.quit {
		t.Fatal("menu Quit")
	}

	h.key(tcell.KeyF9)
	h.runes("o")
	h.runes("a")
	h.sees("+==")
	h.key(tcell.KeyF9)
	h.key(tcell.KeyEsc)

	h.key(tcell.KeyCtrlL)
	h.dialog("Log")
	h.key(tcell.KeyEsc)

	h.u.themeDialog()
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)
	if h.u.theme.Name != look.Mono {
		t.Fatalf("theme = %s", h.u.theme.Name)
	}

	h.screen.SetSize(60, 20)
	h.sees("Terminal too small")
	h.screen.SetSize(132, 43)
	h.sees("10Quit")
}

func TestEveryMenuEntryOpens(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "f", "x")
	h.put(h.right, "f", "x")
	h.start()
	for title := range menuTitles {
		h.u.openMenu(title)
		for i := range h.u.menu.items {
			h.u.openMenu(title)
			h.cursorOn("f")
			h.u.menuRun(i)
			h.render()
			h.u.dialogs, h.u.pane().rename = nil, nil
			h.until("settled", func() bool { return !h.u.panes[0].loading && !h.u.panes[1].loading })
		}
		h.u.menu.open = false
	}
}

func TestSitesAndSFTP(t *testing.T) {
	h := newHarness(t)
	srv := testutil.Start(t)
	remote := t.TempDir()
	h.put(remote, "server.txt", "from the server")
	h.put(h.left, "local.txt", "from here")
	h.start()

	h.u.siteManager()
	h.runes("n")
	h.dialog("Site")
	fill := func(value string) {
		h.key(tcell.KeyCtrlU)
		h.runes(value)
		h.key(tcell.KeyTab)
	}
	fill("box")
	fill("")
	fill(srv.Host)
	fill(strconv.Itoa(srv.Port))
	fill(testutil.User)
	h.key(tcell.KeyTab) // auth
	h.key(tcell.KeyTab) // key file
	h.runes(testutil.RemotePath(remote))
	h.render()
	h.u.topDialog().press(0)
	h.noDialogNamed("Site")
	sites, err := h.u.opts.Store.LoadSites()
	if err != nil || len(sites) != 1 || sites[0].InitialDir != testutil.RemotePath(remote) || sites[0].Port != srv.Port {
		t.Fatalf("saved %+v %v", sites, err)
	}
	// Password only, so that no agent or key file of this machine is used.
	h.u.opts.Sites[0].Auth = []config.AuthMethod{config.AuthPassword}

	h.runes("e")
	h.dialog("Site")
	h.key(tcell.KeyEsc)
	h.u.dialogs = nil

	h.key(tcell.KeyTab) // right panel
	h.key(tcell.KeyF2, tcell.ModAlt)
	h.dialog("Right panel")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)
	h.dialog("Unknown host")
	h.sees("fingerprint")
	h.runes("s")
	h.dialog("Password")
	h.runes(testutil.Password)
	if strings.Contains(h.render(), testutil.Password) {
		t.Fatal("password shown")
	}
	h.key(tcell.KeyEnter)
	h.until("remote listing", func() bool { return !h.u.pane().loading && h.u.pane().sess.remote() })
	h.sees("server.txt")
	h.sees(" SFTP ")

	h.cursorOn("server.txt")
	h.key(tcell.KeyF5)
	h.dialog("Copy")
	h.key(tcell.KeyEnter)
	h.idle()
	if !exists(filepath.Join(h.left, "server.txt")) {
		t.Fatal("download failed")
	}
	h.key(tcell.KeyTab)
	h.cursorOn("local.txt")
	h.key(tcell.KeyF5)
	h.dialog("Copy")
	h.key(tcell.KeyEnter)
	h.idle()
	if !exists(filepath.Join(remote, "local.txt")) {
		t.Fatal("upload failed")
	}

	h.key(tcell.KeyTab)
	h.key(tcell.KeyCtrlD)
	h.until("disconnect", func() bool { return !h.u.pane().loading && !h.u.pane().sess.remote() })
	if len(h.u.sessions) != 0 {
		t.Fatal("connection kept")
	}

	h.u.siteManager()
	h.runes("d")
	h.dialog("Delete site")
	h.runes("d")
	if len(h.u.opts.Sites) != 0 {
		t.Fatal("site not deleted")
	}
}

func (h *harness) noDialogNamed(title string) {
	h.t.Helper()
	for _, d := range h.u.dialogs {
		if d.title == title {
			h.t.Fatalf("dialog %q still open\n%s", title, h.render())
		}
	}
}

func TestChangedHostKeyDialog(t *testing.T) {
	h := newHarness(t)
	srv := testutil.Start(t)
	other, _ := testutil.NewSigner(t)
	addr := net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
	writeKnownHost(t, h.u.opts.Dirs.KnownHostsFile(), addr, other.PublicKey())
	h.start()
	h.u.openSite(h.u.pane(), config.Site{Host: srv.Host, Port: srv.Port, User: testutil.User,
		Auth: []config.AuthMethod{config.AuthPassword}}, "")
	h.dialog("HOST KEY CHANGED")
	h.sees("Recorded: SHA256:")
	h.sees("Offered:  SHA256:")
	if h.u.pane().sess.remote() {
		t.Fatal("panel switched to the untrusted server")
	}

	// Anything but "yes" keeps the record.
	h.runes("r")
	h.dialog("Replace host key")
	h.runes("y")
	h.key(tcell.KeyEnter)
	h.dialog("Replace host key")
	h.key(tcell.KeyEsc)
	h.noDialog()

	h.u.openSite(h.u.pane(), config.Site{Host: srv.Host, Port: srv.Port, User: testutil.User,
		Auth: []config.AuthMethod{config.AuthPassword}}, testutil.RemotePath(h.right))
	h.dialog("HOST KEY CHANGED")
	h.runes("r")
	h.dialog("Replace host key")
	h.runes("yes")
	h.key(tcell.KeyEnter)
	// Trusted now, so the connection goes on to the login.
	h.dialog("Password")
	h.runes(testutil.Password)
	h.key(tcell.KeyEnter)
	h.until("remote listing", func() bool { return !h.u.pane().loading && h.u.pane().sess.remote() })
}

func writeKnownHost(t *testing.T, path, addr string, key ssh.PublicKey) {
	t.Helper()
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, key) + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMouse(t *testing.T) {
	h := newHarness(t)
	h.put(h.left, "sub/x", "")
	h.put(h.left, "f.txt", "x")
	h.start()
	h.render()
	// Rows start below the menu, the frame and the header.
	h.u.HandleMouse(mouseDown, 50, 3, 0)
	if h.u.active != 1 {
		t.Fatal("click did not activate the right panel")
	}
	h.u.HandleMouse(mouseRight, 3, 5, 0)
	if h.u.active != 0 || !h.u.pane().marks["f.txt"] {
		t.Fatalf("right click: %v", h.u.pane().marks)
	}
	h.u.HandleMouse(mouseDown, 3, 4, 0)
	h.u.HandleMouse(mouseUp, 60, 4, 0)
	h.dialog("Copy")
	h.key(tcell.KeyEsc)
	h.u.HandleMouse(mouseDouble, 3, 4, 0)
	h.until("sub", func() bool { return !h.u.pane().loading && strings.HasSuffix(h.u.pane().dir, "sub") })
	h.u.HandleMouse(mouseDown, 2, 0, 0)
	h.sees("Change location")
	h.u.HandleMouse(mouseDown, 70, 15, 0)
	if h.u.menu.open {
		t.Fatal("menu stayed open")
	}
	h.u.HandleMouse(mouseDown, 2, 24, 0)
	h.dialog("Help")
}

func TestDropAndTitle(t *testing.T) {
	h := newHarness(t)
	dropped := h.put(t.TempDir(), "dropped.txt", "x")
	h.start()
	h.u.opts.Host = &Host{}
	h.render()
	if !strings.HasPrefix(h.u.title, "TwinFerry – ") {
		t.Fatalf("title %q", h.u.title)
	}
	h.u.drop(Drop{X: 60, Y: 5, Paths: []string{dropped}})
	h.idle()
	if !exists(filepath.Join(h.right, "dropped.txt")) || h.u.active != 1 {
		t.Fatal("not uploaded to the panel under the pointer")
	}
}

func TestQuickFilter(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"Report-1.txt", "report-2.log", "notes.txt", "sub/inner"} {
		h.put(h.left, name, "x")
	}
	h.start()
	shown := func() string { return strings.Join(h.names(0), " ") }
	full := shown()

	h.key(tcell.KeyCtrlA)
	h.runes("rep")
	if got := shown(); got != ".. Report-1.txt report-2.log" {
		t.Fatalf("filtered = %q", got)
	}
	h.sees("Filter: rep (2) | 2 files")
	if e, _ := h.u.pane().current(); e.Name != "Report-1.txt" {
		t.Fatalf("cursor on %q", e.Name)
	}
	// Marked files that are filtered out are not operated on.
	if sel := h.u.pane().selection(); len(sel) != 2 {
		t.Fatalf("selection %d", len(sel))
	}
	// "-" belongs to the name while filtering.
	h.runes("ort-2")
	if got := shown(); got != ".. report-2.log" {
		t.Fatalf("filtered = %q", got)
	}
	h.key(tcell.KeyBackspace2)
	if got := shown(); got != ".. Report-1.txt report-2.log" {
		t.Fatalf("after backspace = %q", got)
	}
	h.key(tcell.KeyCtrlR)
	h.until("reload", func() bool { return !h.u.pane().loading })
	if h.u.pane().filter != "report-" {
		t.Fatal("refresh dropped the filter")
	}
	h.key(tcell.KeyEsc)
	if shown() != full || h.u.esc {
		t.Fatalf("after Esc = %q", shown())
	}
	h.runes("*.txt")
	if h.u.pane().filter != ".txt" {
		t.Fatalf("\"*\" first is a command, filter = %q", h.u.pane().filter)
	}
	h.key(tcell.KeyEsc)
	h.runes("s")
	h.key(tcell.KeyHome)
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)
	h.until("sub", func() bool { return !h.u.pane().loading && strings.HasSuffix(h.u.pane().dir, "sub") })
	if h.u.pane().filter != "" {
		t.Fatal("filter kept in another directory")
	}
}

// fakeFS serves a fixed listing for the snapshot.
type fakeFS struct {
	vfs.FS
	id   string
	kind vfs.Kind
}

func (f fakeFS) ID() string                 { return f.id }
func (f fakeFS) Kind() vfs.Kind             { return f.kind }
func (f fakeFS) Join(elem ...string) string { return strings.Join(elem, "/") }

func TestMainScreenSnapshot(t *testing.T) {
	h := newHarness(t)
	u := h.u
	at := func(day, month, hour, minute int) time.Time {
		return time.Date(2026, time.Month(month), day, hour, minute, 0, 0, time.Local)
	}
	up := func(when time.Time) vfs.Entry { return vfs.Entry{Name: parentName, IsDir: true, ModTime: when} }
	dir := func(name string, when time.Time) vfs.Entry {
		return vfs.Entry{Name: name, IsDir: true, ModTime: when, Mode: fs.ModeDir | 0o755}
	}
	file := func(name string, size int64, when time.Time) vfs.Entry {
		return vfs.Entry{Name: name, Size: size, ModTime: when, Mode: 0o644}
	}
	web := &session{label: "web01", conn: conn.New(conn.Options{}), fs: fakeFS{id: "sftp://web01", kind: vfs.SFTP}}
	local := &session{label: "Local", fs: fakeFS{id: "local", kind: vfs.Local}}

	left, right := u.panes[0], u.panes[1]
	left.sess, left.dir = web, "/var/www"
	left.entries = []vfs.Entry{
		up(at(18, 12, 9, 14)), dir("assets", at(17, 12, 22, 3)),
		file(".htaccess", 612, at(1, 12, 16, 20)), file("backup.tar.gz", 812<<20, at(18, 12, 3, 0)),
		file("index.php", 4812, at(18, 12, 8, 55)),
	}
	left.marks = map[string]bool{"backup.tar.gz": true, ".htaccess": true}
	left.cursor = 4
	right.sess, right.dir = local, `C:\Projects\site`
	right.entries = []vfs.Entry{
		up(at(18, 12, 10, 2)), dir("css", at(2, 12, 11, 40)), dir("js", at(2, 12, 11, 40)),
		file("favicon.ico", 15086, at(30, 11, 17, 21)), file("index.html", 9377, at(18, 12, 9, 58)),
	}
	right.cursor = 1
	u.now = func() time.Time { return at(19, 12, 14, 32).Add(7 * time.Second) }
	mb := int64(1 << 20)
	job := func(id int) *jobView {
		return &jobView{id: id, from: "web01", to: "db01", strategy: transfer.StrategyRelay,
			bytes: 570 * mb, total: 1000 * mb, items: map[int]itemProgress{1: {speed: 38.2 * float64(mb)}}}
	}
	u.jobs = []*jobView{job(1), job(2), job(3)}
	defer func() { u.jobs = nil }()

	got := h.render()
	golden := filepath.Join("testdata", "main_80x25.txt")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Fatalf("screen differs from %s:\n%s", golden, got)
	}

	// The colours of STYLE §3 at telling places.
	theme := look.MustClassic()
	cells, w, _ := h.screen.GetContents()
	lines := strings.Split(got, "\n")
	for _, c := range []struct {
		text string
		role look.Role
	}{
		{"Left", look.MenubarHotkey}, {" SFTP ", look.BadgeOK}, {" web01:/var/www", look.PanelTitleActive},
		{"assets", look.PanelDir}, {".htaccess", look.PanelSelected}, {"index.php", look.PanelCursor},
		{"favicon.ico", look.Panel}, {"Name", look.PanelHeader}, {"2 files", look.PanelSummary},
		{"No transfers", ""}, {"Help", look.KeybarLabel},
	} {
		if c.role == "" {
			continue
		}
		found := false
		for y, line := range lines {
			if i := strings.Index(line, c.text); i >= 0 && !found {
				found = true
				x := len([]rune(line[:i]))
				if style := cells[y*w+x].Style; style != theme.Style(c.role, false) && style != theme.Style(c.role, true) {
					t.Errorf("%q is not drawn as %s", c.text, c.role)
				}
			}
		}
		if !found {
			t.Errorf("%q not on screen", c.text)
		}
	}
}
