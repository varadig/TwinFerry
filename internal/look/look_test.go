package look

import (
	"math"
	"slices"
	"testing"
)

func luminance(rgb int32) float64 {
	channel := func(v int32) float64 {
		c := float64(v&0xff) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(rgb>>16) + 0.7152*channel(rgb>>8) + 0.0722*channel(rgb)
}

func contrast(p Pair) float64 {
	a, b := luminance(p.Fg.RGB), luminance(p.Bg.RGB)
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}

// Exempt in every theme (STYLE §3), and the DOS colours kept for the classic look.
var (
	dimmed  = []Role{PanelHidden, MenuDisabled, LogDebug, Shadow}
	classic = []Role{
		MenubarHotkey, MenuHotkey, PanelCursorSelected, PanelLinkBroken, BadgeBusy,
		DialogFrame, DialogTitle, DialogHotkey, DialogCheckFocused, ButtonDefault, ButtonFocused, LogError,
	}
)

func TestShippedThemes(t *testing.T) {
	for _, name := range Shipped() {
		t.Run(name, func(t *testing.T) {
			theme, err := Load(name, "")
			if err != nil {
				t.Fatal(err)
			}
			if theme.Name != name {
				t.Fatalf("name = %q", theme.Name)
			}
			for _, role := range Roles {
				pair, ok := theme.Colors(role)
				if !ok {
					t.Errorf("%s does not resolve", role)
					continue
				}
				exempt := slices.Contains(dimmed, role) || (name == Classic && slices.Contains(classic, role))
				if got := contrast(pair); !exempt && got < 4.5 {
					t.Errorf("%s: contrast %.2f", role, got)
				}
			}
		})
	}
}

func TestParse(t *testing.T) {
	theme, err := Parse([]byte(`{"name":"x","roles":{"panel":{"fg":"white","bg":"#102030"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := theme.Colors(PanelCursorSelected); !ok || p.Bg.RGB != 0x102030 || p.Fg.Index != 15 {
		t.Fatalf("inherited %+v %v", p, ok)
	}
	if _, ok := theme.Colors(Menu); ok {
		t.Fatal("undefined role resolved")
	}
	for name, data := range map[string]string{
		"role":   `{"roles":{"panel.nope":{"fg":"white","bg":"blue"}}}`,
		"colour": `{"roles":{"panel":{"fg":"teal","bg":"blue"}}}`,
		"group":  `{"groups":[{"group":"g","role":"nope"}]}`,
		"json":   `{`,
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("bad %s accepted", name)
		}
	}
	if _, err := Load("../x", t.TempDir()); err == nil {
		t.Error("path in theme name accepted")
	}
}

func TestGroups(t *testing.T) {
	theme := MustClassic()
	tests := []struct {
		name string
		exec bool
		want Role
	}{
		{"backup.TAR.GZ", false, PanelArchive},
		{"run.sh", false, PanelExec},
		{"binary", true, PanelExec},
		{"a.zip", true, PanelArchive},
		{"readme.txt", false, ""},
	}
	for _, tt := range tests {
		if got := theme.GroupRole(tt.name, tt.exec); got != tt.want {
			t.Errorf("%s = %q", tt.name, got)
		}
	}
}
