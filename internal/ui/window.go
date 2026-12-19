//go:build cgo

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
	"github.com/gdamore/tcell/v2"

	"github.com/varadig/TwinFerry/internal/tui"
	"github.com/varadig/TwinFerry/internal/ui/cellscreen"
	"github.com/varadig/TwinFerry/packaging/icon"
)

const (
	blinkInterval = 530 * time.Millisecond
	maxZoom       = 3
)

// grid is the only widget of the window: the character cells and their input.
type grid struct {
	widget.BaseWidget
	screen *cellscreen.Screen
	raster *canvas.Raster
	window fyne.Window

	mu       sync.Mutex
	fontFile string
	pixels   image.Point // size of the last frame
	fonts    map[int]*cellscreen.Font
	zoom     int // steps added to the scale of the display

	shift bool
}

func newGrid(screen *cellscreen.Screen, window fyne.Window) *grid {
	g := &grid{screen: screen, window: window, fonts: map[int]*cellscreen.Font{}}
	g.raster = canvas.NewRaster(g.render)
	g.raster.ScaleMode = canvas.ImageScalePixels
	g.ExtendBaseWidget(g)
	return g
}

func (g *grid) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(g.raster) }

func (g *grid) MinSize() fyne.Size { return fyne.NewSize(360, 200) }

// render is called with the size of the widget in device pixels.
func (g *grid) render(width, height int) image.Image {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pixels = image.Pt(width, height)
	ratio := 1.0
	if w := g.Size().Width; w > 0 {
		ratio = float64(width) / float64(w)
	}
	// The VGA font stays sharp at whole multiples only.
	scale := max(1, min(2*maxZoom, int(math.Round(ratio))+g.zoom))
	font := g.fonts[scale]
	if font == nil {
		var err error
		if font, err = cellscreen.NewFont(g.fontFile, float64(scale)); err != nil {
			// The built-in font was loaded at start-up, so only a user's file fails.
			g.fontFile = ""
			if font, err = cellscreen.NewFont("", float64(scale)); err != nil {
				return image.NewRGBA(image.Rect(0, 0, width, height))
			}
		}
		g.fonts[scale] = font
	}
	g.screen.Fit(width, height, font)
	return g.screen.Frame()
}

func (g *grid) post(events ...tcell.Event) {
	for _, ev := range events {
		_ = g.screen.PostEvent(ev)
	}
}

// cell converts a position within the widget to grid coordinates.
func (g *grid) cell(pos fyne.Position) (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	size := g.Size()
	if size.Width <= 0 || size.Height <= 0 {
		return 0, 0
	}
	w, h := g.screen.CellSize()
	cols, rows := g.screen.Size()
	x := int(pos.X/size.Width*float32(g.pixels.X)) / w
	y := int(pos.Y/size.Height*float32(g.pixels.Y)) / h
	return max(0, min(x, cols-1)), max(0, min(y, rows-1))
}

func (g *grid) FocusGained() {}
func (g *grid) FocusLost()   { g.shift = false }

// AcceptsTab keeps Tab for switching panels.
func (g *grid) AcceptsTab() bool { return true }

func (g *grid) TypedRune(r rune) { g.post(tcell.NewEventKey(tcell.KeyRune, r, 0)) }

func (g *grid) TypedKey(ev *fyne.KeyEvent) {
	var mods tcell.ModMask
	if g.shift {
		mods = tcell.ModShift
	}
	if out := keyEvent(ev.Name, mods); out != nil {
		g.post(out)
	}
}

func isShift(name fyne.KeyName) bool {
	return name == desktop.KeyShiftLeft || name == desktop.KeyShiftRight
}

func (g *grid) KeyDown(ev *fyne.KeyEvent) {
	if isShift(ev.Name) {
		g.shift = true
	}
}

func (g *grid) KeyUp(ev *fyne.KeyEvent) {
	if isShift(ev.Name) {
		g.shift = false
	}
}

func (g *grid) paste() {
	g.post(pasteEvents(fyne.CurrentApp().Clipboard().Content())...)
}

// TypedShortcut receives every Ctrl and Alt combination.
func (g *grid) TypedShortcut(s fyne.Shortcut) {
	var name fyne.KeyName
	var mods fyne.KeyModifier
	switch s := s.(type) {
	case *fyne.ShortcutPaste:
		g.paste()
		return
	case *fyne.ShortcutCopy:
		name, mods = fyne.KeyC, fyne.KeyModifierControl
		if s.Secondary {
			name = fyne.KeyInsert
		}
	case *fyne.ShortcutCut:
		name, mods = fyne.KeyX, fyne.KeyModifierControl
		if s.Secondary {
			name, mods = fyne.KeyDelete, fyne.KeyModifierShift
		}
	case *fyne.ShortcutSelectAll:
		name, mods = fyne.KeyA, fyne.KeyModifierControl
	case *fyne.ShortcutUndo:
		name, mods = fyne.KeyZ, fyne.KeyModifierControl
	case *fyne.ShortcutRedo:
		name, mods = fyne.KeyY, fyne.KeyModifierControl
	case *desktop.CustomShortcut:
		name, mods = s.KeyName, s.Modifier
	default:
		return
	}
	if step, ok := zoomKey(name, mods); ok {
		g.mu.Lock()
		if step == 0 {
			g.zoom = 0
		} else {
			g.zoom = max(-maxZoom, min(maxZoom, g.zoom+step))
		}
		g.mu.Unlock()
		g.raster.Refresh()
		return
	}
	if ev := comboEvent(name, mods); ev != nil {
		g.post(ev)
	}
}

func (g *grid) mouse(pos fyne.Position, buttons tcell.ButtonMask, m fyne.KeyModifier) {
	x, y := g.cell(pos)
	g.post(tcell.NewEventMouse(x, y, buttons, modifiers(m)))
}

func (g *grid) MouseDown(ev *desktop.MouseEvent) {
	g.window.Canvas().Focus(g)
	g.mouse(ev.Position, buttonMask(ev.Button), ev.Modifier)
}

func (g *grid) MouseUp(ev *desktop.MouseEvent) { g.mouse(ev.Position, tcell.ButtonNone, ev.Modifier) }

func (g *grid) Scrolled(ev *fyne.ScrollEvent) {
	switch {
	case ev.Scrolled.DY > 0:
		g.mouse(ev.Position, tcell.WheelUp, 0)
	case ev.Scrolled.DY < 0:
		g.mouse(ev.Position, tcell.WheelDown, 0)
	}
}

func capture(window fyne.Window, path string) error {
	img := window.Canvas().Capture()
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("write screenshot: %w", err)
	}
	return errors.Join(png.Encode(f, img), f.Close())
}

// Run opens the window and shows the interface until the user quits. It must be
// called from the main goroutine.
func Run(ctx context.Context, opts Options) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Toolkit failures such as a missing display surface as panics.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("window: %v", p)
		}
	}()

	a := app.NewWithID("io.github.varadig.TwinFerry")
	a.SetIcon(fyne.NewStaticResource("twinferry.svg", icon.SVG))
	window := a.NewWindow("TwinFerry")
	window.SetPadded(false)

	font, err := cellscreen.NewFont("", 1)
	if err != nil {
		return err
	}
	screen := cellscreen.New(font)
	g := newGrid(screen, window)
	if file := opts.TUI.Settings.UI.FontFile; file != "" {
		if _, err := cellscreen.NewFont(file, 1); err != nil && opts.TUI.Log != nil {
			opts.TUI.Log.Error("font rejected", "error", err)
		} else {
			g.fontFile = file
		}
	}

	drops := make(chan tui.Drop, 4)
	closing := make(chan struct{}, 1)
	shown := make(chan struct{})
	var once sync.Once
	screen.OnShow = func() {
		once.Do(func() { close(shown) })
		fyne.Do(g.raster.Refresh)
	}
	screen.OnTitle = func(title string) { fyne.Do(func() { window.SetTitle(title) }) }
	screen.OnClipboard = func(data []byte) {
		text := string(data)
		fyne.Do(func() { a.Clipboard().SetContent(text) })
	}

	window.SetContent(g)
	window.Resize(fyne.NewSize(1080, 576))
	window.Canvas().Focus(g)
	window.SetCloseIntercept(func() {
		select {
		case closing <- struct{}{}:
		default:
		}
	})
	window.SetOnDropped(func(pos fyne.Position, uris []fyne.URI) {
		x, y := g.cell(pos)
		var paths []string
		for _, u := range uris {
			if u.Scheme() == "file" {
				paths = append(paths, u.Path())
			}
		}
		if len(paths) == 0 {
			return
		}
		select {
		case drops <- tui.Drop{X: x, Y: y, Paths: paths}:
		default:
		}
	})

	options := opts.TUI
	options.Host = &tui.Host{Screen: screen, Drops: drops, CloseRequests: closing}

	finished := make(chan error, 1)
	a.Lifecycle().SetOnStarted(func() {
		go func() {
			runErr := tui.Run(ctx, options)
			finished <- runErr
			fyne.Do(a.Quit)
		}()
		go func() {
			ticker := time.NewTicker(blinkInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if screen.Blink() {
						fyne.Do(g.raster.Refresh)
					}
				}
			}
		}()
		if opts.SelfTest {
			go func() {
				<-shown
				// Gives the window time to lay out and the panels to load.
				time.Sleep(1500 * time.Millisecond)
				var shotErr error
				fyne.DoAndWait(func() {
					if opts.Screenshot != "" {
						shotErr = capture(window, opts.Screenshot)
					}
				})
				if shotErr != nil && options.Log != nil {
					options.Log.Error("self test", "error", shotErr)
				}
				cancel()
			}()
		}
	})

	window.ShowAndRun()
	cancel()
	select {
	case err = <-finished:
		return err
	case <-time.After(15 * time.Second):
		return errors.New("the interface did not shut down in time")
	}
}
