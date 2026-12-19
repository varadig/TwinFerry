package tui

import (
	"context"
	"os"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// screenView adapts the UI to the tview application, which runs the event loop.
type screenView struct {
	*tview.Box
	ui *UI
}

func (v screenView) Draw(screen tcell.Screen) {
	v.ui.Draw(screen)
	if v.ui.clipboard != nil {
		screen.SetClipboard(v.ui.clipboard)
		v.ui.clipboard = nil
	}
}

func (v screenView) MouseHandler() func(tview.MouseAction, *tcell.EventMouse, func(tview.Primitive)) (bool, tview.Primitive) {
	kinds := map[tview.MouseAction]mouseKind{
		tview.MouseLeftDown: mouseDown, tview.MouseLeftUp: mouseUp, tview.MouseLeftDoubleClick: mouseDouble,
		tview.MouseRightDown: mouseRight, tview.MouseScrollUp: mouseWheelUp, tview.MouseScrollDown: mouseWheelDown,
	}
	return func(action tview.MouseAction, ev *tcell.EventMouse, _ func(tview.Primitive)) (bool, tview.Primitive) {
		kind, ok := kinds[action]
		if !ok {
			return false, nil
		}
		x, y := ev.Position()
		v.ui.HandleMouse(kind, x, y, ev.Modifiers())
		return true, nil
	}
}

func (v screenView) PasteHandler() func(string, func(tview.Primitive)) {
	return func(s string, _ func(tview.Primitive)) { v.ui.paste(s) }
}

// Run shows the interface in the terminal, or in opts.Host, until the user quits or ctx ends.
func Run(ctx context.Context, opts Options) error {
	u := New(ctx, opts)
	app := tview.NewApplication()
	u.quit = app.Stop

	var drops <-chan Drop
	var closing <-chan struct{}
	if h := opts.Host; h != nil {
		app.SetScreen(h.Screen)
		drops, closing = h.Drops, h.CloseRequests
	}
	app.SetRoot(screenView{tview.NewBox(), u}, true)
	app.EnableMouse(true)
	app.EnablePaste(true)
	app.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		u.HandleKey(ev)
		return nil
	})

	stopped := make(chan struct{})
	go func() {
		// Drives the clock and expires the messages of the queue line.
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case f := <-u.tasks:
				app.QueueUpdateDraw(f)
			case <-tick.C:
				app.QueueUpdateDraw(func() {})
			case d := <-drops:
				app.QueueUpdateDraw(func() { u.drop(d) })
			case <-closing:
				app.QueueUpdateDraw(u.confirmQuit)
			case <-ctx.Done():
				app.Stop()
				return
			case <-stopped:
				return
			}
		}
	}()

	left, err := os.Getwd()
	if err != nil {
		left = u.homeDir()
	}
	u.Start(left, u.homeDir())

	err = app.Run()
	close(stopped)
	u.Close()
	return err
}
