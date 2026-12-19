// Package look holds the palette, colour roles, themes and glyphs of STYLE.md.
package look

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// Role names a use of colour; code refers to roles only, never to colours.
type Role string

const (
	Desktop         Role = "desktop"
	Menubar         Role = "menubar"
	MenubarHotkey   Role = "menubar.hotkey"
	MenubarSelected Role = "menubar.selected"
	MenubarClock    Role = "menubar.clock"
	Menu            Role = "menu"
	MenuFrame       Role = "menu.frame"
	MenuHotkey      Role = "menu.hotkey"
	MenuSelected    Role = "menu.selected"
	MenuDisabled    Role = "menu.disabled"
	MenuShortcut    Role = "menu.shortcut"
	Queueline       Role = "queueline"
	QueuelineError  Role = "queueline.error"
	KeybarNum       Role = "keybar.num"
	KeybarLabel     Role = "keybar.label"

	Panel               Role = "panel"
	PanelFrame          Role = "panel.frame"
	PanelTitle          Role = "panel.title"
	PanelTitleActive    Role = "panel.title.active"
	PanelHeader         Role = "panel.header"
	PanelDir            Role = "panel.dir"
	PanelExec           Role = "panel.exec"
	PanelArchive        Role = "panel.archive"
	PanelHidden         Role = "panel.hidden"
	PanelLink           Role = "panel.link"
	PanelLinkBroken     Role = "panel.link.broken"
	PanelSelected       Role = "panel.selected"
	PanelCursor         Role = "panel.cursor"
	PanelCursorSelected Role = "panel.cursor.selected"
	PanelStatus         Role = "panel.status"
	PanelSummary        Role = "panel.summary"
	PanelLoading        Role = "panel.loading"

	BadgeOK   Role = "badge.sftp.ok"
	BadgeBusy Role = "badge.sftp.busy"
	BadgeDown Role = "badge.sftp.down"

	Dialog             Role = "dialog"
	DialogFrame        Role = "dialog.frame"
	DialogTitle        Role = "dialog.title"
	DialogHotkey       Role = "dialog.hotkey"
	DialogInput        Role = "dialog.input"
	DialogInputFocused Role = "dialog.input.focused"
	DialogCheck        Role = "dialog.check"
	DialogCheckFocused Role = "dialog.check.focused"
	DialogList         Role = "dialog.list"
	DialogListSelected Role = "dialog.list.selected"
	DialogError        Role = "dialog.error"
	DialogWarningTitle Role = "dialog.warning.title"
	Button             Role = "button"
	ButtonDefault      Role = "button.default"
	ButtonFocused      Role = "button.focused"
	ButtonShadow       Role = "button.shadow"
	Shadow             Role = "shadow"
	ProgressFill       Role = "progress.fill"
	ProgressEmpty      Role = "progress.empty"
	Info               Role = "info"

	Viewer       Role = "viewer"
	ViewerHeader Role = "viewer.header"
	ViewerSearch Role = "viewer.search"
	LogDebug     Role = "log.debug"
	LogInfo      Role = "log.info"
	LogWarn      Role = "log.warn"
	LogError     Role = "log.error"
)

// Roles lists every role a theme may define.
var Roles = []Role{
	Desktop, Menubar, MenubarHotkey, MenubarSelected, MenubarClock, Menu, MenuFrame, MenuHotkey,
	MenuSelected, MenuDisabled, MenuShortcut, Queueline, QueuelineError, KeybarNum, KeybarLabel,
	Panel, PanelFrame, PanelTitle, PanelTitleActive, PanelHeader, PanelDir, PanelExec, PanelArchive,
	PanelHidden, PanelLink, PanelLinkBroken, PanelSelected, PanelCursor, PanelCursorSelected,
	PanelStatus, PanelSummary, PanelLoading, BadgeOK, BadgeBusy, BadgeDown, Dialog, DialogFrame,
	DialogTitle, DialogHotkey, DialogInput, DialogInputFocused, DialogCheck, DialogCheckFocused,
	DialogList, DialogListSelected, DialogError, DialogWarningTitle, Button, ButtonDefault,
	ButtonFocused, ButtonShadow, Shadow, ProgressFill, ProgressEmpty, Info, Viewer, ViewerHeader,
	ViewerSearch, LogDebug, LogInfo, LogWarn, LogError,
}

var vga = []struct {
	name string
	hex  int32
}{
	{"black", 0x000000}, {"blue", 0x0000AA}, {"green", 0x00AA00}, {"cyan", 0x00AAAA},
	{"red", 0xAA0000}, {"magenta", 0xAA00AA}, {"brown", 0xAA5500}, {"lightgray", 0xAAAAAA},
	{"darkgray", 0x555555}, {"lightblue", 0x5555FF}, {"lightgreen", 0x55FF55}, {"lightcyan", 0x55FFFF},
	{"lightred", 0xFF5555}, {"lightmagenta", 0xFF55FF}, {"yellow", 0xFFFF55}, {"white", 0xFFFFFF},
}

// Color is a palette index (0-15) or an RGB value.
type Color struct {
	Index int // -1 for hex colours
	RGB   int32
}

func parseColor(s string) (Color, error) {
	for i, c := range vga {
		if c.name == s {
			return Color{i, c.hex}, nil
		}
	}
	if len(s) == 7 && s[0] == '#' {
		if v, err := strconv.ParseInt(s[1:], 16, 32); err == nil {
			return Color{-1, int32(v)}, nil
		}
	}
	return Color{}, fmt.Errorf("unknown colour %q", s)
}

func (c Color) tcell(truecolor bool) tcell.Color {
	if !truecolor && c.Index >= 0 {
		return tcell.PaletteColor(c.Index)
	}
	return tcell.NewHexColor(c.RGB)
}

// Pair is the foreground and background of a role.
type Pair struct{ Fg, Bg Color }

// Group highlights files by name.
type Group struct {
	Group    string   `json:"group"`
	Role     Role     `json:"role"`
	Patterns []string `json:"patterns"`
	ExecBit  bool     `json:"execBit,omitempty"`
}

// Theme maps roles to colours.
type Theme struct {
	Name   string
	Groups []Group
	roles  map[Role]Pair
}

type themeFile struct {
	Name    string `json:"name"`
	Palette string `json:"palette"`
	Roles   map[Role]struct {
		Fg string `json:"fg"`
		Bg string `json:"bg"`
	} `json:"roles"`
	Groups []Group `json:"groups"`
}

// Parse reads a theme. Unknown roles and colours reject the whole theme.
func Parse(data []byte) (*Theme, error) {
	var f themeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse theme: %w", err)
	}
	t := &Theme{Name: f.Name, Groups: f.Groups, roles: map[Role]Pair{}}
	for role, c := range f.Roles {
		if !slices.Contains(Roles, role) {
			return nil, fmt.Errorf("theme %s: unknown role %q", f.Name, role)
		}
		fg, err := parseColor(c.Fg)
		if err != nil {
			return nil, fmt.Errorf("theme %s, role %s: %w", f.Name, role, err)
		}
		bg, err := parseColor(c.Bg)
		if err != nil {
			return nil, fmt.Errorf("theme %s, role %s: %w", f.Name, role, err)
		}
		t.roles[role] = Pair{fg, bg}
	}
	for _, g := range t.Groups {
		if !slices.Contains(Roles, g.Role) {
			return nil, fmt.Errorf("theme %s, group %s: unknown role %q", f.Name, g.Group, g.Role)
		}
	}
	return t, nil
}

//go:embed themes/*.json
var builtin embed.FS

// Names of the shipped themes.
const (
	Classic      = "dn-classic"
	Mono         = "dn-mono"
	Midnight     = "midnight"
	HighContrast = "high-contrast"
)

// Shipped lists the built-in themes.
func Shipped() []string { return []string{Classic, Mono, Midnight, HighContrast} }

// Load returns a shipped theme, or else <userDir>/<name>.json.
func Load(name, userDir string) (*Theme, error) {
	data, err := builtin.ReadFile(path.Join("themes", name+".json"))
	if err != nil {
		if userDir == "" || name != filepath.Base(name) {
			return nil, fmt.Errorf("unknown theme %q", name)
		}
		if data, err = os.ReadFile(filepath.Join(userDir, name+".json")); err != nil {
			return nil, fmt.Errorf("load theme %s: %w", name, err)
		}
	}
	return Parse(data)
}

// MustClassic returns the default theme, which is embedded and tested.
func MustClassic() *Theme {
	t, err := Load(Classic, "")
	if err != nil {
		panic(err)
	}
	return t
}

// Colors returns the colours of a role, inheriting from its parent roles.
func (t *Theme) Colors(r Role) (Pair, bool) {
	for {
		if p, ok := t.roles[r]; ok {
			return p, true
		}
		i := strings.LastIndexByte(string(r), '.')
		if i < 0 {
			return Pair{}, false
		}
		r = r[:i]
	}
}

// Style is the terminal style of a role. Without truecolor the 16 named
// colours use the terminal's ANSI palette.
func (t *Theme) Style(r Role, truecolor bool) tcell.Style {
	p, ok := t.Colors(r)
	if !ok {
		p, _ = MustClassic().Colors(r)
	}
	return tcell.StyleDefault.Foreground(p.Fg.tcell(truecolor)).Background(p.Bg.tcell(truecolor))
}

// GroupRole returns the highlight of a file name, or "".
func (t *Theme) GroupRole(name string, executable bool) Role {
	lower := strings.ToLower(name)
	for _, g := range t.Groups {
		if g.ExecBit && executable {
			return g.Role
		}
		for _, p := range g.Patterns {
			if ok, err := path.Match(strings.ToLower(p), lower); err == nil && ok {
				return g.Role
			}
		}
	}
	return ""
}
