//go:build cgo

package ui

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/tui"
	"github.com/varadig/TwinFerry/internal/ui/cellscreen"
)

// TestInputReachesTheInterface drives the running interface through the
// widget's input methods, without a real window.
func TestInputReachesTheInterface(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	test.NewTempApp(t)

	font, err := cellscreen.NewFont("", 1)
	if err != nil {
		t.Fatal(err)
	}
	screen := cellscreen.New(font)
	// Copies the text on the goroutine that draws, which owns the cells.
	frames := make(chan string, 1024)
	screen.OnShow = func() {
		cells, w, _ := screen.GetContents()
		var b strings.Builder
		for i, c := range cells {
			b.WriteString(string(c.Runes))
			if w > 0 && i%w == w-1 {
				b.WriteByte('\n')
			}
		}
		select {
		case frames <- b.String():
		default:
		}
	}

	g := newGrid(screen, nil)
	window := test.NewTempWindow(t, g)
	g.window = window
	window.Resize(fyne.NewSize(900, 480))
	g.render(900, 480)

	dirs := appdirs.Dirs{Root: t.TempDir()}
	if err := dirs.Ensure(); err != nil {
		t.Fatal(err)
	}
	left := t.TempDir()
	if err := os.WriteFile(filepath.Join(left, "seen.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(left)
	log := slog.New(slog.DiscardHandler)
	closing := make(chan struct{}, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- tui.Run(ctx, tui.Options{
			Dirs: dirs, Store: config.New(dirs), Settings: config.DefaultSettings(), Log: log,
			HostKeys: conn.NewHostKeys(dirs.KnownHostsFile(), log),
			Host:     &tui.Host{Screen: screen, CloseRequests: closing},
		})
	}()

	last := ""
	expect := func(what string, ok func(string) bool) {
		t.Helper()
		deadline := time.After(15 * time.Second)
		for !ok(last) {
			select {
			case last = <-frames:
			case <-deadline:
				t.Fatalf("timed out waiting for %s\n%s", what, last)
			}
		}
	}
	shows := func(s string) func(string) bool {
		return func(f string) bool { return strings.Contains(f, s) }
	}
	gone := func(s string) func(string) bool {
		return func(f string) bool { return !strings.Contains(f, s) }
	}

	// The grid has the size of the widget, not the default 80x25.
	expect("a 100x30 grid", func(f string) bool {
		lines := strings.Split(f, "\n")
		return len(lines) == 31 && len([]rune(lines[0])) == 100
	})
	expect("the listing", shows("seen.txt"))

	g.TypedKey(&fyne.KeyEvent{Name: fyne.KeyF1})
	expect("help", shows("switch panel"))
	g.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	expect("help closed", gone("switch panel"))

	g.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyN, Modifier: fyne.KeyModifierControl})
	expect("the location dialog", shows("Or an address"))
	g.TypedKey(&fyne.KeyEvent{Name: fyne.KeyTab})
	for _, r := range "typed-host" {
		g.TypedRune(r)
	}
	expect("typed text", shows("typed-host"))
	g.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	expect("dialog closed", gone("Or an address"))

	// A click on "1Help" in the key bar.
	click := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	click.Position = fyne.NewPos(20, 472)
	g.MouseDown(click)
	g.MouseUp(click)
	expect("help by mouse", shows("switch panel"))
	g.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	expect("help closed again", gone("switch panel"))

	closing <- struct{}{}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("close request ignored")
	}
}
