package look

// Glyphs are the characters the screens are drawn with (STYLE §6).
type Glyphs struct {
	// Double frame.
	TopLeft, TopRight, BottomLeft, BottomRight, Horizontal, Vertical rune
	// Single frame and separators.
	SingleTopLeft, SingleTopRight, SingleBottomLeft, SingleBottomRight rune
	Line, Column, TeeLeft, TeeRight, SepLeft, SepRight, SepJoin        rune

	ProgressFill, ProgressEmpty                          rune
	ShadowUpper, ShadowLower                             rune // half blocks of button shadows
	Fill                                                 rune
	SortAsc, SortDesc, Link, Ellipsis, Bullet, Play, Bad rune
}

// Unicode and ASCII are the two glyph sets; a zero rune is not drawn.
var (
	Unicode = Glyphs{
		TopLeft: '╔', TopRight: '╗', BottomLeft: '╚', BottomRight: '╝', Horizontal: '═', Vertical: '║',
		SingleTopLeft: '┌', SingleTopRight: '┐', SingleBottomLeft: '└', SingleBottomRight: '┘',
		Line: '─', Column: '│', TeeLeft: '├', TeeRight: '┤', SepLeft: '╟', SepRight: '╢', SepJoin: '┴',
		ProgressFill: '█', ProgressEmpty: '░', ShadowUpper: '▀', ShadowLower: '▄', Fill: '░',
		SortAsc: '▲', SortDesc: '▼', Link: '→', Ellipsis: '…', Bullet: '•', Play: '▶', Bad: '×',
	}
	ASCII = Glyphs{
		TopLeft: '+', TopRight: '+', BottomLeft: '+', BottomRight: '+', Horizontal: '=', Vertical: '|',
		SingleTopLeft: '+', SingleTopRight: '+', SingleBottomLeft: '+', SingleBottomRight: '+',
		Line: '-', Column: '|', TeeLeft: '+', TeeRight: '+', SepLeft: '+', SepRight: '+', SepJoin: '+',
		ProgressFill: '#', ProgressEmpty: '.', Fill: ' ',
		SortAsc: '^', SortDesc: 'v', Link: '>', Ellipsis: '}', Bullet: '*', Play: '>', Bad: 'x',
	}
)

// Layout metrics in cells.
const (
	MinWidth    = 80
	MinHeight   = 24
	SizeColumn  = 8
	TimeColumn  = 5
	PermColumn  = 10
	OwnerColumn = 8
	KeySlot     = 8
)
