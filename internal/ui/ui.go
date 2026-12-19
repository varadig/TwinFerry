// Package ui is the Fyne host of the graphical TwinFerry: it shows the screens of
// internal/tui in a window. Nothing else may import Fyne.
package ui

import "github.com/varadig/TwinFerry/internal/tui"

// Options of the window.
type Options struct {
	TUI tui.Options
	// SelfTest closes the window after the first frame.
	SelfTest bool
	// Screenshot, when set with SelfTest, receives a PNG of that frame.
	Screenshot string
}
