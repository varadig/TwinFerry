package cellscreen

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Px437 IBM VGA 9x16 by VileR, CC BY-SA 4.0 (see THIRD_PARTY.md).
//
//go:embed fonts/Px437_IBM_VGA_9x16.ttf
var vgaData []byte

// pixelSize is the design height of the VGA font; multiples of it stay sharp.
const pixelSize = 16

type face struct {
	font *sfnt.Font
	face font.Face
}

func newFace(data []byte, size float64) (face, error) {
	f, err := opentype.Parse(data)
	if err != nil {
		return face{}, err
	}
	ff, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return face{}, err
	}
	return face{f, ff}, nil
}

func (f face) has(r rune) bool {
	var b sfnt.Buffer
	i, err := f.font.GlyphIndex(&b, r)
	return err == nil && i != 0
}

type tileKey struct {
	state cellState
	span  int
}

// Font renders cells at one size. It is used by one screen at a time.
type Font struct {
	Width, Height int
	ascent        int
	primary       face
	fallback      face
	tiles         map[tileKey]*image.RGBA
}

// NewFont loads the font file at path, or the built-in VGA font when path is
// empty, at an integer or fractional scale of 16 pixels.
func NewFont(path string, scale float64) (*Font, error) {
	size := pixelSize * scale
	data := vgaData
	if path != "" {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			return nil, fmt.Errorf("load font: %w", err)
		}
	}
	primary, err := newFace(data, size)
	if err != nil {
		return nil, fmt.Errorf("load font %s: %w", path, err)
	}
	fallback, err := newFace(gomono.TTF, size)
	if err != nil {
		return nil, fmt.Errorf("load fallback font: %w", err)
	}
	advance, ok := primary.face.GlyphAdvance('M')
	m := primary.face.Metrics()
	if !ok || advance <= 0 {
		return nil, fmt.Errorf("load font %s: no usable glyphs", path)
	}
	ascent, descent := m.Ascent.Round(), m.Descent.Round()
	return &Font{
		Width: max(1, advance.Round()), Height: max(1, ascent+descent), ascent: ascent,
		primary: primary, fallback: fallback, tiles: map[tileKey]*image.RGBA{},
	}, nil
}

func (f *Font) wide(r rune) bool { return r >= 0x1100 && uniseg.StringWidth(string(r)) == 2 }

func rgba(c tcell.Color, fallback color.RGBA) color.RGBA {
	r, g, b := c.RGB()
	if r < 0 {
		return fallback
	}
	return color.RGBA{uint8(r), uint8(g), uint8(b), 255}
}

const maxTiles = 8192

func (f *Font) tile(state cellState, span int) *image.RGBA {
	key := tileKey{state, span}
	if t, ok := f.tiles[key]; ok {
		return t
	}
	if len(f.tiles) >= maxTiles {
		clear(f.tiles)
	}
	fgColor, bgColor, attrs := state.style.Decompose()
	fg := rgba(fgColor, color.RGBA{0xAA, 0xAA, 0xAA, 255})
	bg := rgba(bgColor, color.RGBA{0, 0, 0, 255})
	if attrs&tcell.AttrReverse != 0 {
		fg, bg = bg, fg
	}
	if state.cursor {
		fg, bg = bg, fg
	}
	t := image.NewRGBA(image.Rect(0, 0, f.Width*span, f.Height))
	draw.Draw(t, t.Rect, image.NewUniform(bg), image.Point{}, draw.Src)

	for i, r := range []rune(state.text) {
		switch {
		case r == ' ' || r == 0:
		case i == 0 && drawBox(t, r, fg):
		default:
			use := f.primary
			if !use.has(r) {
				use = f.fallback
				if !use.has(r) {
					if i > 0 {
						continue
					}
					r = '?'
				}
			}
			d := font.Drawer{Dst: t, Src: image.NewUniform(fg), Face: use.face, Dot: fixed.P(0, f.ascent)}
			// Combining marks are drawn over the base glyph.
			d.DrawString(string(r))
		}
	}
	if attrs&tcell.AttrUnderline != 0 {
		draw.Draw(t, image.Rect(0, f.Height-max(1, f.Height/16), t.Rect.Dx(), f.Height), image.NewUniform(fg), image.Point{}, draw.Src)
	}
	f.tiles[key] = t
	return t
}
