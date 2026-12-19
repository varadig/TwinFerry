package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/look"
	"github.com/varadig/TwinFerry/internal/transfer"
)

const progressCells = 15

type itemProgress struct {
	bytes, total int64
	speed        float64
}

type jobView struct {
	id           int
	job          transfer.Job
	from, to     string
	state        transfer.State
	strategy     transfer.Strategy
	items        map[int]itemProgress
	bytes, total int64
	paused       bool
	finished     bool
	summary      transfer.Summary
}

func strategyText(s transfer.Strategy) string {
	switch s {
	case transfer.StrategyRelay:
		return "Relay" + "·this PC"
	case transfer.StrategyRename:
		return "Rename"
	default:
		return "Local"
	}
}

func (j *jobView) speed() float64 {
	var s float64
	for _, it := range j.items {
		s += it.speed
	}
	return s
}

func (j *jobView) percent() int {
	if j.total <= 0 {
		if j.finished {
			return 100
		}
		return 0
	}
	return int(min(100, j.bytes*100/j.total))
}

// addJob queues a job and shows it.
func (u *UI) addJob(job transfer.Job, from, to string) {
	id := u.queue.Add(job)
	v := &jobView{id: id, job: job, from: from, to: to, state: transfer.Running, paused: job.Paused,
		strategy: transfer.Plan(job.Src, job.Dst, job.Options.Move), items: map[int]itemProgress{}}
	u.jobs = append(u.jobs, v)
	go u.watchJob(id)
}

func (u *UI) watchJob(id int) {
	summary, err := u.queue.Wait(u.ctx, id)
	if err != nil {
		return
	}
	u.post(func() { u.jobFinished(id, summary) })
}

func (u *UI) job(id int) *jobView {
	i := slices.IndexFunc(u.jobs, func(j *jobView) bool { return j.id == id })
	if i < 0 {
		return nil
	}
	return u.jobs[i]
}

func (u *UI) jobFinished(id int, s transfer.Summary) {
	j := u.job(id)
	if j == nil {
		return
	}
	j.finished, j.summary = true, s
	switch {
	case s.Cancelled > 0:
		j.state = transfer.Cancelled
	case s.Failed > 0:
		j.state = transfer.Failed
	default:
		j.state, j.bytes = transfer.Done, j.total
	}
	clear(j.items)
	u.reloadShowing(j.job.Dst, j.job.Src)
	if s.Failed > 0 {
		u.failureDialog(j)
	}
}

func (u *UI) failureDialog(j *jobView) {
	var lines []string
	for i, f := range j.summary.Failures {
		if i == 6 {
			lines = append(lines, fmt.Sprintf("and %d more (see the log)", len(j.summary.Failures)-i))
			break
		}
		lines = append(lines, wrap(f.Err.Error(), textColumns)...)
	}
	all := make([]string, len(j.summary.Failures))
	for i, f := range j.summary.Failures {
		all[i] = f.From + ": " + f.Err.Error()
	}
	u.push(&dialog{title: fmt.Sprintf("%d items failed", j.summary.Failed), width: 56, error: true,
		items: []widget{text(lines...)},
		buttons: []dialogButton{
			{label: "~O~K"},
			{label: "~R~etry", action: func() { u.retryJob(j) }},
			{label: "~C~opy", keep: true, action: func() { u.clipboard = []byte(strings.Join(all, "\n")) }},
		}})
}

func (u *UI) retryJob(j *jobView) {
	id, ok := u.queue.Retry(j.id)
	if !ok {
		return
	}
	v := &jobView{id: id, job: j.job, from: j.from, to: j.to, state: transfer.Running,
		strategy: j.strategy, items: map[int]itemProgress{}}
	u.jobs = append(u.jobs, v)
	go u.watchJob(id)
}

func (u *UI) apply(e transfer.Event) {
	j := u.job(e.JobID)
	if j == nil || j.finished {
		return
	}
	if e.ItemID == 0 {
		j.paused = e.State == transfer.Paused
		return
	}
	old := j.items[e.ItemID]
	now := itemProgress{bytes: e.Bytes, total: e.Total}
	switch e.State {
	case transfer.Running:
		now.speed = e.Speed
		if e.Speed == 0 {
			now.speed = old.speed
		}
	case transfer.Done:
		now.bytes = e.Total
	}
	j.bytes += now.bytes - old.bytes
	j.total += now.total - old.total
	j.items[e.ItemID] = now
}

// watchQueue forwards events to the UI loop in batches.
func (u *UI) watchQueue(events <-chan transfer.Event) {
	for e := range events {
		batch := []transfer.Event{e}
	drain:
		for len(batch) < 1000 {
			select {
			case e, ok := <-events:
				if !ok {
					break drain
				}
				batch = append(batch, e)
			default:
				break drain
			}
		}
		u.post(func() {
			for _, e := range batch {
				u.apply(e)
			}
		})
		// Redrawing more often than this is wasted work.
		select {
		case <-time.After(50 * time.Millisecond):
		case <-u.ctx.Done():
		}
	}
}

// bar draws a progress bar and returns its width.
func bar(c *canvas, x, y, width, percent int, fill, empty look.Role) int {
	full := width * percent / 100
	c.fill(x, y, full, 1, c.glyphs.ProgressFill, fill)
	c.fill(x+full, y, width-full, 1, c.glyphs.ProgressEmpty, empty)
	return width
}

func (u *UI) drawQueueLine(c *canvas, y int) {
	c.fill(0, y, c.w, 1, ' ', look.Queueline)
	if u.note != "" && u.now().Before(u.noteTill) {
		c.text(1, y, c.w-2, u.note, look.QueuelineError)
		return
	}
	var shown *jobView
	waiting := 0
	for _, j := range u.jobs {
		if j.finished {
			continue
		}
		waiting++
		if shown == nil || (shown.paused && !j.paused) {
			shown = j
		}
	}
	if shown == nil {
		c.text(1, y, c.w-2, "No transfers", look.Queueline)
		return
	}
	icon := string(c.glyphs.Play)
	if shown.paused {
		icon = "||"
	}
	x := 1
	arrow := " " + string(c.glyphs.Link) + " "
	x += c.text(x, y, c.w-x, icon+" "+fitName(shown.from, 16, c.glyphs.Ellipsis)+arrow+
		fitName(shown.to, 16, c.glyphs.Ellipsis)+"  "+strategyText(shown.strategy)+"  ", look.Queueline)
	x += bar(c, x, y, min(progressCells, max(0, c.w-x)), shown.percent(), look.Queueline, look.Queueline)
	speed := shown.speed()
	info := fmt.Sprintf("  %d%%  %s/s  %s", shown.percent(), unitSize(int64(speed)), etaText(shown.total-shown.bytes, speed))
	if waiting > 1 {
		more := fmt.Sprintf("   +%d queued", waiting-1)
		if textWidth(info+more) > c.w-x {
			more = fmt.Sprintf("  +%d", waiting-1)
		}
		info += more
	}
	c.text(x, y, c.w-x, info, look.Queueline)
}

func (u *UI) jobLine(j *jobView) string {
	state := j.state.String()
	if j.paused && !j.finished {
		state = "paused"
	}
	route := fitName(j.from, 11, u.ellipsis()) + " > " + fitName(j.to, 11, u.ellipsis())
	line := fmt.Sprintf("%2d %-25s %-9s %3d%%", j.id, route, state, j.percent())
	switch {
	case j.finished:
		line += fmt.Sprintf("  %d ok %d skip %d fail", j.summary.Done, j.summary.Skipped, j.summary.Failed)
	default:
		line += fmt.Sprintf("  %s/s  %s", unitSize(int64(j.speed())), etaText(j.total-j.bytes, j.speed()))
	}
	return line
}

func (u *UI) queueDialog() {
	list := &listBox{rows: 10}
	d := &dialog{title: "Transfer queue", width: 78, zoom: true, items: []widget{list}}
	d.refresh = func() {
		list.items = list.items[:0]
		for _, j := range u.jobs {
			list.items = append(list.items, u.jobLine(j))
		}
		list.clamp()
	}
	selected := func() *jobView {
		if list.sel < 0 || list.sel >= len(u.jobs) {
			return nil
		}
		return u.jobs[list.sel]
	}
	d.buttons = []dialogButton{
		{label: "~P~ause/resume", keep: true, action: func() {
			if j := selected(); j != nil && !j.finished {
				if j.paused {
					u.queue.Resume(j.id)
				} else {
					u.queue.Pause(j.id)
				}
				j.paused = !j.paused
			}
		}},
		{label: "~S~top", keep: true, action: func() {
			if j := selected(); j != nil {
				u.queue.Cancel(j.id)
			}
		}},
		{label: "~R~etry", keep: true, action: func() {
			if j := selected(); j != nil && j.finished {
				u.retryJob(j)
			}
		}},
		{label: "C~l~ear done", keep: true, action: func() {
			u.jobs = slices.DeleteFunc(u.jobs, func(j *jobView) bool { return j.finished })
		}},
		{label: "~C~lose"},
	}
	u.push(d)
}

var errCancelled = errors.New("the dialog was cancelled")

// ask opens a dialog from a background goroutine and waits for the answer.
// build must call reply at most once.
func ask[T any](ctx context.Context, u *UI, build func(reply func(T, error)) *dialog) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	var d *dialog
	u.post(func() {
		if ctx.Err() != nil {
			return
		}
		d = build(func(v T, err error) { ch <- result{v, err} })
		cancel := d.cancel
		d.cancel = func() {
			if cancel != nil {
				cancel()
			}
			var zero T
			select {
			case ch <- result{zero, errCancelled}:
			default:
			}
		}
		focus := d.focus
		u.push(d)
		if focus > 0 {
			d.focus = focus
		}
	})
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		u.post(func() {
			if d != nil {
				u.closeDialog(d)
			}
		})
		var zero T
		return zero, ctx.Err()
	}
}

// resolveConflict asks about an existing destination file.
func (u *UI) resolveConflict(ctx context.Context, c transfer.Conflict) (transfer.Resolution, error) {
	return ask(ctx, u, func(reply func(transfer.Resolution, error)) *dialog {
		all := check("Apply to all files of this job", false)
		answer := func(p config.ConflictPolicy) func() {
			return func() { reply(transfer.Resolution{Policy: p, ApplyToAll: all.on[0]}, nil) }
		}
		iso := u.opts.Settings.UI.ISODate
		info := func(label string, size int64, t time.Time) string {
			return fmt.Sprintf("%-9s %15s bytes  %s %s", label, grouped(size), dateText(t, iso), timeText(t))
		}
		skip := answer(config.ConflictSkip)
		return &dialog{title: "File exists", width: 66,
			items: []widget{
				text(shortenPath(c.To, textColumns, u.ellipsis()), "",
					info("Existing:", c.Existing.Size, c.Existing.ModTime),
					info("Source:", c.Source.Size, c.Source.ModTime), ""),
				all,
			},
			def: 1,
			buttons: []dialogButton{
				{label: "~O~verwrite", action: answer(config.ConflictOverwrite)},
				{label: "~S~kip", action: skip},
				{label: "~N~ewer", action: answer(config.ConflictOverwriteIfNewer)},
				{label: "~R~ename", action: answer(config.ConflictRename)},
				{label: "Stop ~j~ob", action: func() {
					u.queue.Cancel(c.JobID)
					reply(transfer.Resolution{}, errCancelled)
				}},
			},
			cancel: skip,
			// Skip is focused (two widgets precede the buttons), so a stray Enter
			// replaces nothing.
			focus: 3,
		}
	})
}
