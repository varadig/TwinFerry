//go:build cgo

package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"github.com/gdamore/tcell/v2"
)

var specialKeys = map[fyne.KeyName]tcell.Key{
	fyne.KeyReturn: tcell.KeyEnter, fyne.KeyEnter: tcell.KeyEnter, fyne.KeyTab: tcell.KeyTab,
	fyne.KeyEscape: tcell.KeyEsc, fyne.KeyBackspace: tcell.KeyBackspace2, fyne.KeyDelete: tcell.KeyDelete,
	fyne.KeyInsert: tcell.KeyInsert, fyne.KeyUp: tcell.KeyUp, fyne.KeyDown: tcell.KeyDown,
	fyne.KeyLeft: tcell.KeyLeft, fyne.KeyRight: tcell.KeyRight, fyne.KeyHome: tcell.KeyHome,
	fyne.KeyEnd: tcell.KeyEnd, fyne.KeyPageUp: tcell.KeyPgUp, fyne.KeyPageDown: tcell.KeyPgDn,
	fyne.KeyF1: tcell.KeyF1, fyne.KeyF2: tcell.KeyF2, fyne.KeyF3: tcell.KeyF3, fyne.KeyF4: tcell.KeyF4,
	fyne.KeyF5: tcell.KeyF5, fyne.KeyF6: tcell.KeyF6, fyne.KeyF7: tcell.KeyF7, fyne.KeyF8: tcell.KeyF8,
	fyne.KeyF9: tcell.KeyF9, fyne.KeyF10: tcell.KeyF10, fyne.KeyF11: tcell.KeyF11, fyne.KeyF12: tcell.KeyF12,
}

func modifiers(m fyne.KeyModifier) tcell.ModMask {
	var out tcell.ModMask
	for from, to := range map[fyne.KeyModifier]tcell.ModMask{
		fyne.KeyModifierShift: tcell.ModShift, fyne.KeyModifierControl: tcell.ModCtrl,
		fyne.KeyModifierAlt: tcell.ModAlt, fyne.KeyModifierSuper: tcell.ModMeta,
	} {
		if m&from != 0 {
			out |= to
		}
	}
	return out
}

// keyEvent translates a key that does not produce text. It returns nil for the
// others, whose characters arrive separately.
func keyEvent(name fyne.KeyName, mods tcell.ModMask) *tcell.EventKey {
	k, ok := specialKeys[name]
	if !ok {
		return nil
	}
	if k == tcell.KeyTab && mods&tcell.ModShift != 0 {
		k = tcell.KeyBacktab
	}
	return tcell.NewEventKey(k, 0, mods)
}

// comboEvent translates a key pressed with Ctrl or Alt, the way a terminal
// would report it.
func comboEvent(name fyne.KeyName, m fyne.KeyModifier) *tcell.EventKey {
	mods := modifiers(m)
	ctrl, alt := mods&tcell.ModCtrl != 0, mods&tcell.ModAlt != 0
	// Ctrl+Alt is AltGr, which only types characters.
	if ctrl && alt {
		return nil
	}
	if ev := keyEvent(name, mods); ev != nil {
		return ev
	}
	if len(name) != 1 {
		return nil
	}
	c := rune(name[0])
	switch {
	case ctrl && c >= 'A' && c <= 'Z':
		return tcell.NewEventKey(tcell.KeyCtrlA+tcell.Key(c-'A'), 0, mods)
	case ctrl && c >= '0' && c <= '9', alt && c >= '0' && c <= '9':
		return tcell.NewEventKey(tcell.KeyRune, c, mods)
	case alt && c >= 'A' && c <= 'Z':
		return tcell.NewEventKey(tcell.KeyRune, c-'A'+'a', mods)
	}
	return nil
}

// zoomKey reports the font size keys: +1, -1 or 0 to reset.
func zoomKey(name fyne.KeyName, m fyne.KeyModifier) (int, bool) {
	if m&fyne.KeyModifierControl == 0 || m&fyne.KeyModifierAlt != 0 {
		return 0, false
	}
	switch name {
	case fyne.KeyEqual, fyne.KeyPlus:
		return 1, true
	case fyne.KeyMinus:
		return -1, true
	case fyne.Key0:
		return 0, true
	}
	return 0, false
}

func buttonMask(b desktop.MouseButton) tcell.ButtonMask {
	switch b {
	case desktop.MouseButtonPrimary:
		return tcell.ButtonPrimary
	case desktop.MouseButtonSecondary:
		return tcell.ButtonSecondary
	case desktop.MouseButtonTertiary:
		return tcell.ButtonMiddle
	}
	return tcell.ButtonNone
}

// pasteEvents feeds clipboard text in the way a terminal pastes it.
func pasteEvents(text string) []tcell.Event {
	events := []tcell.Event{tcell.NewEventPaste(true)}
	for _, r := range text {
		if r >= ' ' {
			events = append(events, tcell.NewEventKey(tcell.KeyRune, r, 0))
		}
	}
	return append(events, tcell.NewEventPaste(false))
}
