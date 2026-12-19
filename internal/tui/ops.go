package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/varadig/TwinFerry/internal/transfer"
	"github.com/varadig/TwinFerry/internal/vfs"
)

// enter opens the directory under the cursor.
func (u *UI) enter() {
	p := u.pane()
	e, ok := p.current()
	switch {
	case !ok || p.loading:
	case e.Name == parentName:
		u.goUp()
	case e.IsDir:
		u.load(p, p.sess, p.pathOf(e.Name), "")
	case e.IsLink:
		// Only the server knows whether the link leads to a directory.
		sess, dir, gen := p.sess, p.pathOf(e.Name), p.gen
		go func() {
			target, err := sess.fs.Stat(u.ctx, dir)
			u.post(func() {
				switch {
				case p.gen != gen:
				case err != nil:
					u.showError("Cannot follow link", err)
				case target.IsDir:
					u.load(p, sess, dir, "")
				}
			})
		}()
	}
}

func (u *UI) goUp() {
	p := u.pane()
	if p.loading || isRoot(p.sess.fs, p.dir) {
		return
	}
	u.load(p, p.sess, parentOf(p.sess.fs, p.dir), transfer.Base(p.sess.fs, p.dir))
}

func (u *UI) swap() {
	u.panes[0], u.panes[1] = u.panes[1], u.panes[0]
}

// space marks the entry and measures it when it is a directory.
func (u *UI) space() {
	p := u.pane()
	e, ok := p.current()
	if !ok || p.loading {
		return
	}
	if !e.IsDir || e.Name == parentName {
		u.markAndAdvance()
		return
	}
	p.toggle(e.Name)
	if _, known := p.sizes[e.Name]; known || p.sizing[e.Name] {
		return
	}
	p.sizing[e.Name] = true
	f, dir, gen := p.sess.fs, p.pathOf(e.Name), p.gen
	ctx := u.ctx
	go func() {
		size, err := treeSize(ctx, f, dir, 0)
		u.post(func() {
			if p.gen != gen {
				return
			}
			delete(p.sizing, e.Name)
			if err != nil {
				u.notify("Cannot measure " + e.Name + ": " + err.Error())
				return
			}
			p.sizes[e.Name] = size
		})
	}()
}

func treeSize(ctx context.Context, f vfs.FS, dir string, depth int) (int64, error) {
	if depth > 100 {
		return 0, errors.New("directory tree too deep")
	}
	entries, err := f.List(ctx, dir)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		if e.IsDir {
			n, err := treeSize(ctx, f, f.Join(dir, e.Name), depth+1)
			if err != nil {
				return 0, err
			}
			total += n
		} else if !e.IsLink {
			total += e.Size
		}
	}
	return total, nil
}

func (u *UI) startRename() {
	p := u.pane()
	if e, ok := p.current(); ok && e.Name != parentName && !p.loading {
		p.rename = input("", e.Name)
	}
}

func (u *UI) renameKey(ev *tcell.EventKey) {
	p := u.pane()
	switch ev.Key() {
	case tcell.KeyEsc:
		p.rename = nil
	case tcell.KeyEnter:
		name := p.rename.String()
		p.rename = nil
		if e, ok := p.current(); ok && name != e.Name {
			u.rename(p, e.Name, name)
		}
	default:
		p.rename.key(ev)
	}
}

func (u *UI) rename(p *pane, from, to string) {
	f := p.sess.fs
	if !transfer.SafeName(f, to) {
		u.showError("Cannot rename", fmt.Errorf("%q is not a valid name", to))
		return
	}
	oldPath, newPath, dir, gen := p.pathOf(from), p.pathOf(to), p.dir, p.gen
	go func() {
		var err error
		// Renaming must not replace another file; a change of case finds itself.
		if !strings.EqualFold(from, to) {
			switch _, serr := f.Lstat(u.ctx, newPath); {
			case serr == nil:
				err = fmt.Errorf("%s: %w", newPath, transfer.ErrExists)
			case !errors.Is(serr, fs.ErrNotExist):
				err = serr
			}
		}
		if err == nil {
			err = f.Rename(u.ctx, oldPath, newPath)
		}
		u.post(func() {
			if err != nil {
				u.showError("Cannot rename", err)
			}
			if p.gen == gen && p.dir == dir {
				u.load(p, p.sess, dir, to)
			}
		})
	}()
}

func (u *UI) makeDir(p *pane, name string) {
	if name == "" {
		return
	}
	f := p.sess.fs
	target := name
	if !isAbs(f, name) {
		target = p.pathOf(name)
	}
	first, _, _ := strings.Cut(path.Clean(strings.ReplaceAll(name, `\`, "/")), "/")
	go func() {
		_, err := f.Lstat(u.ctx, target)
		switch {
		case err == nil:
			err = fmt.Errorf("%s: %w", target, transfer.ErrExists)
		case errors.Is(err, fs.ErrNotExist):
			err = f.MkdirAll(u.ctx, target, 0o755)
		}
		u.post(func() {
			if err != nil {
				u.showError("Cannot make directory", err)
				return
			}
			u.load(p, p.sess, p.dir, first)
		})
	}()
}

// remove deletes the entries in the background, behind a cancel button.
func (u *UI) remove(p *pane, entries []vfs.Entry) {
	ctx, cancel := context.WithCancel(u.ctx)
	f, dir := p.sess.fs, p.dir
	status := text("Deleting"+"…", "")
	d := &dialog{title: "Delete", width: 56, items: []widget{status}, cancel: cancel,
		buttons: []dialogButton{{label: "~C~ancel", action: cancel}}}
	u.push(d)
	go func() {
		defer cancel()
		var failed []string
		for i, e := range entries {
			if ctx.Err() != nil {
				break
			}
			u.post(func() {
				status.lines[1] = fmt.Sprintf("%d/%d  %s", i+1, len(entries), fitName(e.Name, 40, '…'))
			})
			target := f.Join(dir, e.Name)
			var err error
			// A link is removed itself, never what it points to.
			if e.IsDir && !e.IsLink {
				err = f.RemoveAll(ctx, target)
			} else {
				err = f.Remove(ctx, target)
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				failed = append(failed, err.Error())
				u.opts.Log.Error("delete failed", "item", target, "error", err)
			}
		}
		u.post(func() {
			u.closeDialog(d)
			u.reloadShowing(f)
			if len(failed) > 0 {
				u.showError("Delete failed", errors.New(strings.Join(failed, "\n")))
			}
		})
	}()
}

// transferRequest is what the copy dialog decided.
type transferRequest struct {
	src, dst *session
	from     []string
	target   string
	base     string // directory a relative target starts in
	options  transfer.Options
	paused   bool
}

// startTransfer works out the destination paths and queues the job.
func (u *UI) startTransfer(r transferRequest) {
	u.starting++
	go func() {
		job, err := r.job(u.ctx)
		u.post(func() {
			u.starting--
			if err != nil {
				u.showError("Cannot start the transfer", err)
				return
			}
			u.addJob(job, r.src.label, r.dst.label)
		})
	}()
}

func (r transferRequest) job(ctx context.Context) (transfer.Job, error) {
	dst := r.dst.fs
	target := r.target
	if target == "" {
		return transfer.Job{}, errors.New("no destination given")
	}
	wantsDir := strings.HasSuffix(target, "/") || (dst.Kind() == vfs.Local && strings.HasSuffix(target, `\`))
	if !isAbs(dst, target) {
		target = dst.Join(r.base, target)
	}
	target = dst.Join(target)
	info, err := dst.Stat(ctx, target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return transfer.Job{}, err
	}
	into := err == nil && info.IsDir
	if !into && (wantsDir || len(r.from) > 1) {
		return transfer.Job{}, fmt.Errorf("%s is not a directory", target)
	}
	job := transfer.Job{Src: r.src.fs, Dst: dst, Options: r.options, Paused: r.paused}
	for _, from := range r.from {
		to := target
		if into {
			name := transfer.Base(r.src.fs, from)
			if !transfer.SafeName(dst, name) {
				return transfer.Job{}, fmt.Errorf("%s: %w", name, transfer.ErrUnsafe)
			}
			to = dst.Join(target, name)
		}
		job.Items = append(job.Items, transfer.Pair{From: from, To: to})
	}
	return job, nil
}

// drop copies files dropped on a pane into its directory.
func (u *UI) drop(d Drop) {
	if u.topDialog() != nil {
		return
	}
	for i, p := range u.panes {
		if d.X < p.x || d.X >= p.x+p.w || d.Y < p.y || d.Y >= p.y+p.h || p.loading {
			continue
		}
		u.active = i
		t := u.opts.Settings.Transfer
		u.startTransfer(transferRequest{
			src: u.local, dst: p.sess, from: d.Paths, base: p.dir,
			// The trailing separator insists on a directory.
			target: p.dir + "/",
			options: transfer.Options{
				Recursive: true, Conflict: t.Conflict, Symlinks: t.Symlinks,
				PreserveMTime: t.PreserveMTime, PreservePermissions: t.PreservePermissions,
			},
		})
		return
	}
}
