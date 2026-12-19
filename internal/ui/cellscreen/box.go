package cellscreen

import (
	"image"
	"image/color"
	"image/draw"
)

// Arm weights of U+2500-U+257F as up, down, left, right: 0 none, 1 light,
// 2 heavy, 3 double. Dashed lines are drawn solid; diagonals are handled apart.
var boxArms = [128]string{
	"0011", "0022", "1100", "2200", "0011", "0022", "1100", "2200", "0011", "0022", "1100", "2200", "0101", "0102", "0201", "0202",
	"0110", "0120", "0210", "0220", "1001", "1002", "2001", "2002", "1010", "1020", "2010", "2020", "1101", "1102", "2101", "1201",
	"2201", "2102", "1202", "2202", "1110", "1120", "2110", "1210", "2210", "2120", "1220", "2220", "0111", "0121", "0112", "0122",
	"0211", "0221", "0212", "0222", "1011", "1021", "1012", "1022", "2011", "2021", "2012", "2022", "1111", "1121", "1112", "1122",
	"2111", "1211", "2211", "2121", "2112", "1221", "1212", "2122", "1222", "2221", "2212", "2222", "0011", "0022", "1100", "2200",
	"0033", "3300", "0103", "0301", "0303", "0130", "0310", "0330", "1003", "3001", "3003", "1030", "3010", "3030", "1103", "3301",
	"3303", "1130", "3310", "3330", "0133", "0311", "0333", "1033", "3011", "3033", "1133", "3311", "3333", "0101", "0110", "1010",
	"1001", "", "", "", "0010", "1000", "0001", "0100", "0020", "2000", "0002", "0200", "0012", "1200", "0021", "2100",
}

// Quadrants of U+2596-U+259F as bits: upper left, upper right, lower left, lower right.
var quadrants = [10]int{4, 8, 1, 13, 9, 7, 11, 2, 6, 14}

// drawBox paints box drawing and block characters, so that they join without
// gaps at any cell size. It reports false for every other rune.
func drawBox(t *image.RGBA, r rune, fg color.RGBA) bool {
	if r < 0x2500 || r > 0x259F {
		return false
	}
	w, h := t.Rect.Dx(), t.Rect.Dy()
	fill := func(x0, y0, x1, y1 int, c color.RGBA) {
		draw.Draw(t, image.Rect(x0, y0, x1, y1).Intersect(t.Rect), image.NewUniform(c), image.Point{}, draw.Src)
	}
	if r >= 0x2580 {
		drawBlock(r, w, h, fg, fill)
		return true
	}
	if r >= 0x2571 && r <= 0x2573 {
		for y := range h {
			x := y * w / h
			if r != 0x2572 {
				fill(w-1-x, y, w-x, y+1, fg)
			}
			if r != 0x2571 {
				fill(x, y, x+1, y+1, fg)
			}
		}
		return true
	}
	drawLines(boxArms[r-0x2500], w, h, fg, t.RGBAAt(0, 0), fill)
	return true
}

// drawLines fills the arms of a line glyph. A double line is a band three
// lines wide whose middle is carved out again, which yields correct corners.
func drawLines(arms string, w, h int, fg, bg color.RGBA, fill func(int, int, int, int, color.RGBA)) {
	up, down, left, right := int(arms[0]-'0'), int(arms[1]-'0'), int(arms[2]-'0'), int(arms[3]-'0')
	lineW, lineH := max(1, (w+4)/9), max(1, h/16)
	thickness := func(weight, line int) int {
		switch weight {
		case 0:
			return 0
		case 1:
			return line
		case 2:
			return 2 * line
		default:
			return 3 * line
		}
	}
	vw := max(thickness(up, lineW), thickness(down, lineW))
	hh := max(thickness(left, lineH), thickness(right, lineH))
	cx, cy := w/2, h/2
	// bandH is the row range of the horizontal part, bandW the column range of
	// the vertical one; arms reach to the far side of the crossing band.
	bandH := hh
	if bandH == 0 {
		bandH = lineH
	}
	bandW := vw
	if bandW == 0 {
		bandW = lineW
	}
	top, leftEdge := cy-bandH/2, cx-bandW/2

	vertical := func(weight int, from, to int) {
		tw := thickness(weight, lineW)
		x := cx - tw/2
		fill(x, from, x+tw, to, fg)
	}
	horizontal := func(weight int, from, to int) {
		th := thickness(weight, lineH)
		y := cy - th/2
		fill(from, y, to, y+th, fg)
	}
	throughV := up > 0 && down > 0 && up != 3
	throughH := left > 0 && right > 0 && left != 3
	// Arms that end at a double line are drawn first, so carving stops them there.
	if up > 0 && (up == 3 || !throughV) {
		vertical(up, 0, top+bandH)
	}
	if down > 0 && (down == 3 || !throughV) {
		vertical(down, top, h)
	}
	if left > 0 && (left == 3 || !throughH) {
		horizontal(left, 0, leftEdge+bandW)
	}
	if right > 0 && (right == 3 || !throughH) {
		horizontal(right, leftEdge, w)
	}

	chX, chY := cx-3*lineW/2+lineW, cy-3*lineH/2+lineH // the carved channels
	innerTop, innerBottom := 0, h
	if left == 3 || right == 3 {
		innerTop, innerBottom = chY, chY+lineH
	}
	innerLeft, innerRight := 0, w
	if up == 3 || down == 3 {
		innerLeft, innerRight = chX, chX+lineW
	}
	if up == 3 {
		end := h
		if left == 3 || right == 3 {
			end = innerBottom
		} else if down == 0 {
			end = top + bandH
		}
		fill(chX, 0, chX+lineW, end, bg)
	}
	if down == 3 {
		start := 0
		if left == 3 || right == 3 {
			start = innerTop
		} else if up == 0 {
			start = top
		}
		fill(chX, start, chX+lineW, h, bg)
	}
	if left == 3 {
		end := w
		if up == 3 || down == 3 {
			end = innerRight
		} else if right == 0 {
			end = leftEdge + bandW
		}
		fill(0, chY, end, chY+lineH, bg)
	}
	if right == 3 {
		start := 0
		if up == 3 || down == 3 {
			start = innerLeft
		} else if left == 0 {
			start = leftEdge
		}
		fill(start, chY, w, chY+lineH, bg)
	}

	// Lines passing through a double line cross it.
	if throughV {
		vertical(up, 0, top+bandH)
		vertical(down, top, h)
	}
	if throughH {
		horizontal(left, 0, leftEdge+bandW)
		horizontal(right, leftEdge, w)
	}
}

func drawBlock(r rune, w, h int, fg color.RGBA, fill func(int, int, int, int, color.RGBA)) {
	switch {
	case r == 0x2580:
		fill(0, 0, w, h/2, fg)
	case r >= 0x2581 && r <= 0x2588: // lower eighths up to the full block
		fill(0, h-h*int(r-0x2580)/8, w, h, fg)
	case r >= 0x2589 && r <= 0x258F: // left eighths
		fill(0, 0, w*int(0x2590-r)/8, h, fg)
	case r == 0x2590:
		fill(w/2, 0, w, h, fg)
	case r >= 0x2591 && r <= 0x2593:
		dot := max(1, h/16)
		for y := 0; y < h; y += dot {
			for x := 0; x < w; x += dot {
				col, row := x/dot, y/dot
				sparse := col%4 == (row%2)*2
				var on bool
				switch r {
				case 0x2591:
					on = sparse
				case 0x2592:
					on = (col+row)%2 == 0
				default:
					on = !sparse
				}
				if on {
					fill(x, y, x+dot, y+dot, fg)
				}
			}
		}
	case r == 0x2594:
		fill(0, 0, w, max(1, h/8), fg)
	case r == 0x2595:
		fill(w-max(1, w/8), 0, w, h, fg)
	default:
		q := quadrants[r-0x2596]
		for bit, rect := range [4]image.Rectangle{
			image.Rect(0, 0, w/2, h/2), image.Rect(w/2, 0, w, h/2),
			image.Rect(0, h/2, w/2, h), image.Rect(w/2, h/2, w, h),
		} {
			if q&(1<<bit) != 0 {
				fill(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Max.Y, fg)
			}
		}
	}
}
