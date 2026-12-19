package cellscreen

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"github.com/gdamore/tcell/v2"
)

var (
	white = color.RGBA{255, 255, 255, 255}
	blue  = color.RGBA{0, 0, 0xAA, 255}
	style = tcell.StyleDefault.Foreground(tcell.NewHexColor(0xFFFFFF)).Background(tcell.NewHexColor(0x0000AA))
)

func newScreen(t *testing.T, scale float64) (*Screen, *Font) {
	t.Helper()
	f, err := NewFont("", scale)
	if err != nil {
		t.Fatal(err)
	}
	s := New(f)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	return s, f
}

func put(s *Screen, x, y int, text string) {
	for _, r := range text {
		s.SetContent(x, y, r, nil, style)
		x++
	}
}

func TestCellMetrics(t *testing.T) {
	for scale, want := range map[float64][2]int{1: {9, 16}, 2: {18, 32}, 3: {27, 48}} {
		f, err := NewFont("", scale)
		if err != nil {
			t.Fatal(err)
		}
		if f.Width != want[0] || f.Height != want[1] {
			t.Errorf("scale %v: %dx%d", scale, f.Width, f.Height)
		}
	}
	if _, err := NewFont("no-such-file.ttf", 1); err == nil {
		t.Error("missing font accepted")
	}
}

// connected reports whether foreground pixels join two edge points.
func connected(img *image.RGBA, from, to image.Point) bool {
	if img.RGBAAt(from.X, from.Y) != white {
		return false
	}
	seen := map[image.Point]bool{from: true}
	todo := []image.Point{from}
	for len(todo) > 0 {
		p := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if p == to {
			return true
		}
		for _, d := range []image.Point{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			n := p.Add(d)
			if n.In(img.Rect) && !seen[n] && img.RGBAAt(n.X, n.Y) == white {
				seen[n] = true
				todo = append(todo, n)
			}
		}
	}
	return false
}

// lineStarts returns the positions where a run of foreground pixels begins.
func lineStarts(img *image.RGBA, start, step image.Point, n int) []int {
	var at []int
	inside := false
	for i := range n {
		on := img.RGBAAt(start.X+i*step.X, start.Y+i*step.Y) == white
		if on && !inside {
			at = append(at, i)
		}
		inside = on
	}
	return at
}

func TestBoxDrawingJoins(t *testing.T) {
	for _, scale := range []float64{1, 1.5, 2, 3} {
		s, f := newScreen(t, scale)
		put(s, 0, 0, "╔═╦═╗")
		put(s, 0, 1, "║ ║ ║")
		put(s, 0, 2, "╟─╨─╢")
		put(s, 0, 3, "╚═══╝")
		s.Show()
		img := s.Frame()
		w, h := f.Width, f.Height

		// Every double line must show two strokes in the straight cells.
		top := lineStarts(img, image.Pt(w+w/2, 0), image.Pt(0, 1), h)
		left := lineStarts(img, image.Pt(0, h+h/2), image.Pt(1, 0), w)
		if len(top) != 2 || len(left) != 2 {
			t.Fatalf("scale %v: double lines %v %v", scale, top, left)
		}
		right := 4*w + left[1]
		tests := []struct {
			name     string
			from, to image.Point
		}{
			{"outer top and left", image.Pt(3*w, top[0]), image.Pt(left[0], 3*h)},
			{"inner top and left", image.Pt(w+w/2, top[1]), image.Pt(left[1], h+h/2)},
			{"right wall", image.Pt(right, h), image.Pt(right, 2*h+h-1)},
			{"left wall through junction", image.Pt(left[0], h), image.Pt(left[0], 2*h+h-1)},
			{"single line meets walls", image.Pt(w, 2*h+h/2), image.Pt(2*w-1, 2*h+h/2)},
		}
		for _, tt := range tests {
			if !connected(img, tt.from, tt.to) {
				t.Errorf("scale %v: %s broken", scale, tt.name)
			}
		}
		// The inner stroke of the frame does not touch the outer one.
		if connected(img, image.Pt(w+w/2, top[0]), image.Pt(w+w/2, top[1])) && scale == 1 {
			// They do join through the tee, never straight down the gap.
			if img.RGBAAt(w+w/2, top[0]+1) == white {
				t.Errorf("scale %v: double line filled", scale)
			}
		}
	}
}

func TestEveryBoxRuneDraws(t *testing.T) {
	for r := rune(0x2500); r <= 0x259F; r++ {
		img := image.NewRGBA(image.Rect(0, 0, 9, 16))
		if !drawBox(img, r, white) {
			t.Fatalf("%U not handled", r)
		}
		drawn := false
		for i := 0; i < len(img.Pix); i += 4 {
			drawn = drawn || img.Pix[i] != 0
		}
		if !drawn {
			t.Errorf("%U %c is blank", r, r)
		}
	}
	if drawBox(image.NewRGBA(image.Rect(0, 0, 9, 16)), 'A', white) {
		t.Error("letter taken for a box character")
	}
}

func TestColoursTextAndCursor(t *testing.T) {
	s, f := newScreen(t, 1)
	put(s, 0, 0, "A é€漢")
	s.Show()
	img := s.Frame()
	if img.RGBAAt(f.Width+4, 8) != blue {
		t.Fatalf("background = %v", img.RGBAAt(f.Width+4, 8))
	}
	ink := func(img *image.RGBA, cell int) int {
		n := 0
		for x := cell * f.Width; x < (cell+1)*f.Width; x++ {
			for y := range f.Height {
				if img.RGBAAt(x, y) != blue {
					n++
				}
			}
		}
		return n
	}
	if ink(img, 0) == 0 || ink(img, 2) == 0 || ink(img, 3) == 0 || ink(img, 1) != 0 {
		t.Fatalf("glyphs: %d %d %d %d", ink(img, 0), ink(img, 1), ink(img, 2), ink(img, 3))
	}

	s.ShowCursor(1, 0)
	s.Show()
	if s.Frame().RGBAAt(f.Width+4, 8) != white {
		t.Fatal("no block cursor")
	}
	if !s.Blink() || s.Frame().RGBAAt(f.Width+4, 8) != blue {
		t.Fatal("cursor did not blink off")
	}
}

func TestResize(t *testing.T) {
	s, f := newScreen(t, 1)
	s.Fit(100*f.Width+5, 30*f.Height+3, f)
	if w, h := s.Size(); w != 100 || h != 30 {
		t.Fatalf("size %dx%d", w, h)
	}
	ev, ok := s.PollEvent().(*tcell.EventResize)
	if !ok {
		t.Fatal("no resize event")
	}
	if w, h := ev.Size(); w != 100 || h != 30 {
		t.Fatalf("event %dx%d", w, h)
	}
	if b := s.Frame().Rect; b.Dx() != 100*f.Width+5 || b.Dy() != 30*f.Height+3 {
		t.Fatalf("image %v", b)
	}
	s.Fini()
	if s.PollEvent() != nil {
		t.Fatal("events after Fini")
	}
}

func TestFitBeforeInit(t *testing.T) {
	f, err := NewFont("", 1)
	if err != nil {
		t.Fatal(err)
	}
	s := New(f)
	s.Fit(100*f.Width, 30*f.Height, f)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	if w, h := s.Size(); w != 100 || h != 30 {
		t.Fatalf("size %dx%d", w, h)
	}
	// The same area again must still correct a grid of another size.
	s.SetSize(80, 25)
	s.Fit(100*f.Width, 30*f.Height, f)
	if w, h := s.Size(); w != 100 || h != 30 {
		t.Fatalf("size %dx%d after reset", w, h)
	}
}

// TestSample writes a picture of the glyphs when TWINFERRY_SAMPLE names a file.
func TestSample(t *testing.T) {
	path := os.Getenv("TWINFERRY_SAMPLE")
	if path == "" {
		t.Skip("TWINFERRY_SAMPLE is not set")
	}
	s, f := newScreen(t, 3)
	for y, line := range []string{"╔═══╦═══╗ ┌─┬─┐", "║ A ║ é ║ │ │ │", "╠═══╬═══╣ ├─┼─┤", "╟───╫───╢ └─┴─┘", "╚═╤═╩═╧═╝ █▓▒░▄▀"} {
		put(s, 1, y, line)
	}
	s.Fit(19*f.Width, 6*f.Height, f)
	s.Show()
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	if err := png.Encode(out, s.Frame()); err != nil {
		t.Fatal(err)
	}
}
