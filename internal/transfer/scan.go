package transfer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/vfs"
)

const (
	partSuffix     = ".twinferry.part"
	maxDepth       = 100
	cleanupTimeout = 10 * time.Second
	windowsLocal   = runtime.GOOS == "windows"
)

func normalize(f vfs.FS, p string) string {
	p = f.Join(p)
	if f.Kind() == vfs.Local && windowsLocal {
		return strings.ToLower(p)
	}
	return p
}

func within(f vfs.FS, parent, child string) bool {
	sep := "/"
	if f.Kind() == vfs.Local {
		sep = string(filepath.Separator)
	}
	return strings.HasPrefix(normalize(f, child), strings.TrimSuffix(normalize(f, parent), sep)+sep)
}

// claimKeys covers both names an item writes to.
func claimKeys(dst vfs.FS, to string) []string {
	p := dst.ID() + "\x00" + normalize(dst, to)
	return []string{p, p + partSuffix}
}

// SafeName reports whether a name from the source can be created on dst without
// escaping its directory or being rewritten by the operating system.
func SafeName(dst vfs.FS, name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return false
	}
	if dst.Kind() == vfs.Local && windowsLocal {
		return filepath.IsLocal(name) && !strings.ContainsAny(name, `\:`) &&
			!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ")
	}
	return true
}

// Base returns the last element of a path of f.
func Base(f vfs.FS, p string) string {
	if f.Kind() == vfs.Local {
		return filepath.Base(p)
	}
	return path.Base(p)
}

func (q *Queue) scan(j *job) {
	for _, p := range j.Items {
		it := q.newItem(p.From, p.To)
		switch {
		case j.Src.ID() == j.Dst.ID() && within(j.Src, p.From, p.To):
			q.report(j, it, Failed, ErrIntoSelf)
		case j.Src.ID() == j.Dst.ID() && j.Src.Join(p.From) == j.Src.Join(p.To):
			q.report(j, it, Failed, ErrSameFile)
		default:
			q.visit(j, it, 0)
		}
	}
}

func (q *Queue) newItem(from, to string) *item {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.lastID++
	return &item{id: q.lastID, from: from, to: to}
}

// report settles an item that needs no worker.
func (q *Queue) report(j *job, it *item, state State, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if errors.Is(err, context.Canceled) {
		state = Cancelled
	}
	q.settle(j, it, state, err)
}

func (q *Queue) visit(j *job, it *item, depth int) {
	ctx := j.ctx
	if err := ctx.Err(); err != nil {
		q.report(j, it, Cancelled, err)
		return
	}
	stat := j.Src.Lstat
	// A symlink named directly without recursion is followed, as cp does.
	if !j.Options.Move && (j.Options.Symlinks == config.SymlinkFollow || (depth == 0 && !j.Options.Recursive)) {
		stat = j.Src.Stat
	}
	err := q.retry(ctx, func(int) (err error) {
		it.entry, err = stat(ctx, it.from)
		return err
	})
	if err != nil {
		q.report(j, it, Failed, err)
		return
	}
	if j.strategy == StrategyRename && q.rename(j, it) {
		return
	}
	switch {
	case it.entry.IsDir:
		q.visitDir(j, it, depth)
	case it.entry.IsLink || it.entry.Mode.IsRegular():
		q.mu.Lock()
		defer q.mu.Unlock()
		if err := ctx.Err(); err != nil {
			q.settle(j, it, Cancelled, err)
			return
		}
		j.queue = append(j.queue, it)
		q.events.send(q.event(j, it, nil))
		q.schedule()
	default:
		q.report(j, it, Failed, ErrSpecial)
	}
}

// rename moves an item within one file system. It reports false when the item
// has to be handled by walking or copying instead.
func (q *Queue) rename(j *job, it *item) bool {
	ctx, dst := j.ctx, j.Dst
	existing, err := dst.Lstat(ctx, it.to)
	absent := errors.Is(err, fs.ErrNotExist)
	switch {
	case err != nil && !absent:
		q.report(j, it, Failed, err)
		return true
	// A change of letter case only finds the source itself.
	case !absent && normalize(dst, it.from) != normalize(dst, it.to):
		if it.entry.IsDir && existing.IsDir {
			return false
		}
		if it.entry.IsDir || existing.IsDir {
			q.report(j, it, Failed, fmt.Errorf("%s: %w", it.to, ErrExists))
			return true
		}
		to, state, err := q.resolve(ctx, j, it, existing)
		if to == "" {
			q.report(j, it, state, err)
			return true
		}
		it.to = to
	}
	err = dst.Rename(ctx, it.from, it.to)
	q.mu.Lock()
	delete(q.claimed, it.claim)
	q.mu.Unlock()
	if err != nil {
		// Only a free destination may be copied to and the source deleted:
		// an existing one could be the source under another name.
		if absent {
			return false
		}
		q.report(j, it, Failed, err)
		return true
	}
	q.report(j, it, Done, nil)
	return true
}

func (q *Queue) visitDir(j *job, it *item, depth int) {
	ctx := j.ctx
	switch {
	case !j.Options.Recursive && !j.Options.Move:
		q.report(j, it, Failed, ErrIsDir)
		return
	case depth >= maxDepth:
		q.report(j, it, Failed, errTooDeep)
		return
	}
	var entries []vfs.Entry
	err := q.retry(ctx, func(int) (err error) {
		if entries, err = j.Src.List(ctx, it.from); err != nil {
			return err
		}
		existing, err := j.Dst.Lstat(ctx, it.to)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := j.Dst.Mkdir(ctx, it.to, 0o700); err != nil {
				return err
			}
			it.created = true
			return nil
		case err != nil:
			return err
		case !existing.IsDir:
			// Also refuses a symlink, which could lead outside the destination.
			return fmt.Errorf("%s is not a directory: %w", it.to, ErrExists)
		}
		return nil
	})
	if err != nil {
		q.report(j, it, Failed, err)
		return
	}
	q.mu.Lock()
	j.dirs = append(j.dirs, it)
	q.mu.Unlock()

	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		names[e.Name] = true
	}
	for _, child := range entries {
		c := q.newItem(j.Src.Join(it.from, child.Name), "")
		switch base, isPart := strings.CutSuffix(child.Name, partSuffix); {
		case !SafeName(j.Dst, child.Name):
			q.report(j, c, Failed, ErrUnsafe)
		case isPart && names[base]:
			// The copy of its sibling would use this name.
			q.report(j, c, Skipped, nil)
		default:
			c.to = j.Dst.Join(it.to, child.Name)
			q.visit(j, c, depth+1)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// finish completes the directories once their content is in place.
func (q *Queue) finish(j *job) {
	defer q.wg.Done()
	// Deepest first, so that changing a child does not touch a finished parent.
	for i := len(j.dirs) - 1; i >= 0; i-- {
		it := j.dirs[i]
		var err error
		if ctxErr := j.ctx.Err(); ctxErr != nil {
			q.report(j, it, Cancelled, ctxErr)
			continue
		}
		if it.created {
			q.attributes(j.ctx, j, it.entry, it.to, 0o755)
		}
		if j.Options.Move {
			err = q.removeMovedDir(j, it)
		}
		switch {
		case err != nil:
			q.report(j, it, Failed, err)
		case it.created || j.Options.Move:
			q.report(j, it, Done, nil)
		default:
			// Nothing was transferred for a directory that was already there.
			q.mu.Lock()
			it.state = Done
			q.events.send(q.event(j, it, nil))
			q.mu.Unlock()
		}
	}
	q.mu.Lock()
	state := Done
	switch {
	case j.ctx.Err() != nil:
		state = Cancelled
	case j.summary.Failed > 0:
		state = Failed
	}
	q.events.send(Event{JobID: j.id, State: state, Strategy: j.strategy})
	q.mu.Unlock()
	close(j.done)
	j.cancel()
}

// removeMovedDir keeps a source directory that still holds skipped or failed items.
func (q *Queue) removeMovedDir(j *job, it *item) error {
	left, err := j.Src.List(j.ctx, it.from)
	if err != nil || len(left) > 0 {
		return err
	}
	return j.Src.Remove(j.ctx, it.from)
}
