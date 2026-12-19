//go:build cgo

package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"github.com/gdamore/tcell/v2"
)

func TestKeyMapping(t *testing.T) {
	ctrl, alt, shift := fyne.KeyModifierControl, fyne.KeyModifierAlt, fyne.KeyModifierShift
	tests := []struct {
		name fyne.KeyName
		mods fyne.KeyModifier
		key  tcell.Key // 0 means no event
		r    rune
	}{
		{name: fyne.KeyF5, key: tcell.KeyF5},
		{name: fyne.KeyReturn, key: tcell.KeyEnter},
		{name: fyne.KeyEnter, key: tcell.KeyEnter},
		{name: fyne.KeyBackspace, key: tcell.KeyBackspace},
		{name: fyne.KeyTab, key: tcell.KeyTab},
		{name: fyne.KeyTab, mods: shift, key: tcell.KeyBacktab},
		{name: fyne.KeyF1, mods: alt, key: tcell.KeyF1},
		{name: fyne.KeyF5, mods: ctrl, key: tcell.KeyF5},
		{name: "R", mods: ctrl, key: tcell.KeyCtrlR},
		{name: "U", mods: ctrl, key: tcell.KeyCtrlU},
		{name: "1", mods: ctrl, key: tcell.KeyRune, r: '1'},
		{name: "7", mods: alt, key: tcell.KeyRune, r: '7'},
		{name: "C", mods: alt, key: tcell.KeyRune, r: 'c'},
		{name: "V", mods: ctrl | alt}, // AltGr
		{name: "A"},                   // text arrives as a rune
		{name: fyne.KeySpace},
	}
	for _, tt := range tests {
		var ev *tcell.EventKey
		if tt.mods&(ctrl|alt) != 0 {
			ev = comboEvent(tt.name, tt.mods)
		} else {
			ev = keyEvent(tt.name, modifiers(tt.mods))
		}
		switch {
		case tt.key == 0:
			if ev != nil {
				t.Errorf("%s %v: unexpected %v", tt.name, tt.mods, ev.Name())
			}
		case ev == nil:
			t.Errorf("%s %v: no event", tt.name, tt.mods)
		case ev.Key() != tt.key || (tt.r != 0 && ev.Rune() != tt.r) || ev.Modifiers()&modifiers(tt.mods) != modifiers(tt.mods):
			t.Errorf("%s %v = %s", tt.name, tt.mods, ev.Name())
		}
	}
}

func TestZoomButtonsAndPaste(t *testing.T) {
	ctrl := fyne.KeyModifierControl
	for name, want := range map[fyne.KeyName]int{fyne.KeyEqual: 1, fyne.KeyMinus: -1, fyne.Key0: 0} {
		if got, ok := zoomKey(name, ctrl); !ok || got != want {
			t.Errorf("zoom %s = %d %v", name, got, ok)
		}
	}
	if _, ok := zoomKey(fyne.KeyMinus, 0); ok {
		t.Error("zoom without Ctrl")
	}
	if buttonMask(desktop.MouseButtonPrimary) != tcell.ButtonPrimary || buttonMask(desktop.MouseButtonSecondary) != tcell.ButtonSecondary {
		t.Error("buttons")
	}
	events := pasteEvents("a\nb")
	if len(events) != 4 {
		t.Fatalf("%d events", len(events))
	}
	if p, ok := events[0].(*tcell.EventPaste); !ok || !p.Start() {
		t.Error("no paste start")
	}
}
