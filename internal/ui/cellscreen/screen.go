// Package cellscreen is a tcell.Screen that renders its character grid into an
// image. It does not depend on the window toolkit showing that image.
package cellscreen

import (
	"image"
	"image/draw"
	"sync"

	"github.com/gdamore/tcell/v2"
)

// Screen keeps the cells in tcell's simulation screen and paints them on Show.
type Screen struct {
	tcell.SimulationScreen

	// The hooks are called from the goroutine that drives the screen. Set them
	// before Init.
	OnShow      func()
	OnClipboard func([]byte)
	OnTitle     func(string)

	events chan tcell.Event
	done   chan struct{}
	once   sync.Once

	mu       sync.Mutex
	font     *Font
	img      *image.RGBA
	painted  []cellState
	cols     int
	blinkOff bool
}

type cellState struct {
	text   string
	style  tcell.Style
	cursor bool
}

// New returns a screen of 80x25 cells drawn with the font.
func New(f *Font) *Screen {
	return &Screen{
		SimulationScreen: tcell.NewSimulationScreen("UTF-8"),
		events:           make(chan tcell.Event, 4096),
		done:             make(chan struct{}),
		font:             f,
	}
}

// Init prepares the grid. The window may have fitted it already, because the
// application initializes its screen only after the window exists.
func (s *Screen) Init() error {
	if err := s.SimulationScreen.Init(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := 80, 25
	if s.img != nil {
		cols, rows = max(1, s.img.Rect.Dx()/s.font.Width), max(1, s.img.Rect.Dy()/s.font.Height)
	}
	s.SetSize(cols, rows)
	s.painted = nil
	return nil
}

// Fini ends the event stream.
func (s *Screen) Fini() {
	s.once.Do(func() {
		close(s.done)
		s.SimulationScreen.Fini()
	})
}

// Colors reports true colour, so that themes use their exact values.
func (s *Screen) Colors() int { return 1 << 24 }

// PollEvent returns the next input event, or nil after Fini.
func (s *Screen) PollEvent() tcell.Event {
	select {
	case ev := <-s.events:
		return ev
	case <-s.done:
		return nil
	}
}

// PostEvent queues an input event without blocking the window.
func (s *Screen) PostEvent(ev tcell.Event) error {
	select {
	case s.events <- ev:
		return nil
	default:
		return tcell.ErrEventQFull
	}
}

func (s *Screen) SetClipboard(data []byte) {
	if s.OnClipboard != nil {
		s.OnClipboard(data)
	}
}

func (s *Screen) SetTitle(title string) {
	if s.OnTitle != nil {
		s.OnTitle(title)
	}
}

// Show paints the changed cells.
func (s *Screen) Show() {
	s.SimulationScreen.Show()
	s.mu.Lock()
	s.paint()
	s.mu.Unlock()
	if s.OnShow != nil {
		s.OnShow()
	}
}

// Sync repaints everything.
func (s *Screen) Sync() {
	s.SimulationScreen.Sync()
	s.mu.Lock()
	s.painted = nil
	s.paint()
	s.mu.Unlock()
	if s.OnShow != nil {
		s.OnShow()
	}
}

// CellSize is the size of one cell in pixels.
func (s *Screen) CellSize() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.font.Width, s.font.Height
}

// Fit sizes the grid to an area of the given pixel size with the font, and
// tells the application when the number of cells changed.
func (s *Screen) Fit(width, height int, f *Font) {
	if width <= 0 || height <= 0 {
		return
	}
	cols, rows := max(1, width/f.Width), max(1, height/f.Height)

	s.mu.Lock()
	defer s.mu.Unlock()
	repaint := s.img == nil || s.img.Rect.Dx() != width || s.img.Rect.Dy() != height || s.font != f
	if repaint {
		s.font = f
		s.img = image.NewRGBA(image.Rect(0, 0, width, height))
		draw.Draw(s.img, s.img.Rect, image.Black, image.Point{}, draw.Src)
		s.painted = nil
	}
	oldCols, oldRows := s.Size()
	if cols != oldCols || rows != oldRows {
		s.SetSize(cols, rows)
		_ = s.PostEvent(tcell.NewEventResize(cols, rows))
	} else if repaint {
		s.paint()
	}
}

// Blink toggles the block cursor and reports whether the image changed.
func (s *Screen) Blink() bool {
	if _, _, visible := s.GetCursor(); !visible {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blinkOff = !s.blinkOff
	s.paint()
	return true
}

// Frame returns a copy of the current image.
func (s *Screen) Frame() *image.RGBA {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.img == nil {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	out := image.NewRGBA(s.img.Rect)
	copy(out.Pix, s.img.Pix)
	return out
}

// paint draws the cells that differ from what the image holds. s.mu is held.
func (s *Screen) paint() {
	cells, w, h := s.GetContents()
	if w <= 0 || h <= 0 || len(cells) < w*h {
		return
	}
	if s.img == nil {
		s.img = image.NewRGBA(image.Rect(0, 0, w*s.font.Width, h*s.font.Height))
	}
	if len(s.painted) != w*h || s.cols != w {
		s.painted, s.cols = make([]cellState, w*h), w
	}
	cx, cy, visible := s.GetCursor()
	for y := range h {
		for x := 0; x < w; x++ {
			i := y*w + x
			state := cellState{
				text:   string(cells[i].Runes),
				style:  cells[i].Style,
				cursor: visible && !s.blinkOff && x == cx && y == cy,
			}
			span := 1
			if r := cells[i].Runes; len(r) > 0 && s.font.wide(r[0]) && x+1 < w {
				span = 2
			}
			if s.painted[i] != state {
				tile := s.font.tile(state, span)
				at := image.Pt(x*s.font.Width, y*s.font.Height)
				draw.Draw(s.img, tile.Rect.Add(at), tile, image.Point{}, draw.Src)
				s.painted[i] = state
				if span == 2 {
					s.painted[i+1] = cellState{}
				}
			}
			x += span - 1
		}
	}
}
