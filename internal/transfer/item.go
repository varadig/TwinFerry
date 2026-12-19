package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/vfs"
)

const (
	// unackedWindow is how far concurrent SFTP writes may leave holes before
	// the end of an interrupted file: 64 requests of 32 KiB, doubled.
	unackedWindow = 4 << 20
	verifyTail    = 64 << 10
	maxRenames    = 10000
)

func (q *Queue) retry(ctx context.Context, fn func(attempt int) error) error {
	for attempt := 0; ; attempt++ {
		err := fn(attempt)
		if err == nil {
			return nil
		}
		if cerr := ctx.Err(); cerr != nil {
			return errors.Join(cerr, err)
		}
		if attempt >= len(q.cfg.RetryDelays) || !transient(err) {
			return classify(err)
		}
		q.cfg.Log.Warn("retrying", "attempt", attempt+1, "error", err)
		select {
		case <-time.After(q.cfg.RetryDelays[attempt]):
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		}
	}
}

// resolve applies the conflict policy to an existing destination. An empty path
// means the item is settled with the returned state and error.
func (q *Queue) resolve(ctx context.Context, j *job, it *item, existing vfs.Entry) (string, State, error) {
	policy, err := q.policy(ctx, j, it, existing)
	if err != nil {
		return "", Failed, err
	}
	overwrite := false
	switch policy {
	case config.ConflictOverwrite:
		overwrite = true
	case config.ConflictOverwriteIfNewer:
		// SFTP keeps whole seconds.
		overwrite = it.entry.ModTime.Truncate(time.Second).After(existing.ModTime.Truncate(time.Second))
	case config.ConflictOverwriteIfSizeDiffs:
		overwrite = it.entry.Size != existing.Size
	case config.ConflictRename:
		to, err := q.freeName(ctx, j, it)
		if err != nil {
			return "", Failed, err
		}
		return to, Running, nil
	case config.ConflictSkip, config.ConflictResume:
		// Resuming continues partial files; a finished file is left alone.
	default:
		return "", Failed, fmt.Errorf("%s: %w", it.to, ErrExists)
	}
	if !overwrite {
		return "", Skipped, nil
	}
	return it.to, Running, nil
}

func (q *Queue) policy(ctx context.Context, j *job, it *item, existing vfs.Entry) (config.ConflictPolicy, error) {
	if p := j.Options.Conflict; p != config.ConflictAsk && p != "" {
		return p, nil
	}
	// One question at a time, and none once "apply to all" was chosen.
	j.askMu.Lock()
	defer j.askMu.Unlock()
	if j.decided != "" {
		return j.decided, nil
	}
	if q.cfg.Resolve == nil {
		return config.ConflictAsk, nil
	}
	r, err := q.cfg.Resolve(ctx, Conflict{JobID: j.id, From: it.from, To: it.to, Source: it.entry, Existing: existing})
	if err != nil {
		return "", fmt.Errorf("%s: %w: %w", it.to, ErrExists, err)
	}
	if r.ApplyToAll {
		j.decided = r.Policy
	}
	return r.Policy, nil
}

// freeName finds "name (n).ext" and claims it.
func (q *Queue) freeName(ctx context.Context, j *job, it *item) (string, error) {
	to := it.to
	base := Base(j.Dst, to)
	dir := to[:len(to)-len(base)]
	stem, ext := base, ""
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		stem, ext = base[:i], base[i:]
	}
	for n := 1; n <= maxRenames; n++ {
		candidate := dir + stem + " (" + strconv.Itoa(n) + ")" + ext
		_, err := j.Dst.Lstat(ctx, candidate)
		if err == nil {
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		keys := claimKeys(j.Dst, candidate)
		q.mu.Lock()
		taken := q.anyClaimed(keys)
		if !taken {
			q.claimed[keys[0]] = true
			it.claim = keys[0]
		}
		q.mu.Unlock()
		if !taken {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s: no free name: %w", to, ErrExists)
}

// transfer copies or moves one file or symlink.
func (q *Queue) transfer(j *job, it *item) (State, error) {
	ctx := j.ctx
	if err := q.gate(ctx, j, it); err != nil {
		return Cancelled, err
	}
	var existing vfs.Entry
	exists := false
	err := q.retry(ctx, func(int) (err error) {
		existing, err = j.Dst.Lstat(ctx, it.to)
		exists = err == nil
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	overwrite := false
	if err == nil && exists {
		if existing.IsDir {
			err = fmt.Errorf("%s is a directory: %w", it.to, ErrExists)
		} else {
			to, state, rerr := q.resolve(ctx, j, it, existing)
			if to == "" {
				if ctx.Err() != nil {
					return Cancelled, ctx.Err()
				}
				return state, rerr
			}
			overwrite = to == it.to
			it.to = to
		}
	}
	if err == nil {
		err = q.copy(ctx, j, it, overwrite)
	}
	if err == nil && j.Options.Move {
		err = q.removeSource(ctx, j, it)
	}
	switch {
	case err == nil:
		return Done, nil
	case ctx.Err() != nil:
		return Cancelled, err
	default:
		return Failed, err
	}
}

// removeSource deletes a moved item after checking that it arrived.
func (q *Queue) removeSource(ctx context.Context, j *job, it *item) error {
	return q.retry(ctx, func(int) error {
		if !it.entry.IsLink {
			src, err := j.Src.Stat(ctx, it.from)
			if err != nil {
				return err
			}
			dst, err := j.Dst.Stat(ctx, it.to)
			if err != nil {
				return err
			}
			if src.Size != dst.Size {
				return fmt.Errorf("%s kept: %w", it.from, ErrVerify)
			}
		}
		return j.Src.Remove(ctx, it.from)
	})
}

// copy writes under the partial name and renames when complete.
func (q *Queue) copy(ctx context.Context, j *job, it *item, overwrite bool) (err error) {
	part := it.to + partSuffix
	keep := j.Options.Conflict == config.ConflictResume
	completed := false

	if !it.entry.IsLink && (j.Src.Kind() == vfs.SFTP || j.Dst.Kind() == vfs.SFTP) {
		select {
		case q.memory <- struct{}{}:
			defer func() { <-q.memory }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	defer func() {
		// A complete part is the only copy left if replacing failed halfway.
		if err == nil || keep || completed {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if rerr := j.Dst.Remove(cleanup, part); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove partial file %s: %w", part, rerr))
		}
	}()

	err = q.retry(ctx, func(attempt int) error {
		if it.entry.IsLink {
			return q.writeLink(ctx, j, it, part)
		}
		// Our own partial file from an earlier attempt is safe to continue.
		return q.writeFile(ctx, j, it, part, keep || attempt > 0)
	})
	if err != nil {
		return err
	}
	return q.retry(ctx, func(int) error {
		rerr := j.Dst.Rename(ctx, part, it.to)
		if rerr == nil || !overwrite {
			return rerr
		}
		if _, err := j.Dst.Lstat(ctx, part); err != nil {
			return errors.Join(rerr, err)
		}
		// Servers without posix-rename refuse to replace a file.
		if err := j.Dst.Remove(ctx, it.to); err != nil {
			return errors.Join(rerr, err)
		}
		completed = true
		if err := j.Dst.Rename(ctx, part, it.to); err != nil {
			return fmt.Errorf("data kept in %s: %w", part, err)
		}
		return nil
	})
}

func (q *Queue) writeLink(ctx context.Context, j *job, it *item, part string) error {
	target, err := j.Src.Readlink(ctx, it.from)
	if err != nil {
		return err
	}
	if err := j.Dst.Remove(ctx, part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return j.Dst.Symlink(ctx, target, part)
}

// resumeOffset returns where to continue a partial file, or 0 to start over.
func resumeOffset(ctx context.Context, j *job, it *item, part string, in vfs.ReadSeekCloser) (int64, error) {
	e, err := j.Dst.Lstat(ctx, part)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !e.Mode.IsRegular() || e.Size > it.entry.Size {
		return 0, nil
	}
	offset := e.Size
	if j.Dst.Kind() == vfs.SFTP {
		offset = max(0, offset-unackedWindow)
	}
	n := min(offset, verifyTail)
	if n == 0 {
		return 0, nil
	}
	old, err := j.Dst.Open(ctx, part)
	if err != nil {
		return 0, err
	}
	defer func() { _ = old.Close() }()
	want, got := make([]byte, n), make([]byte, n)
	for _, r := range []struct {
		f   vfs.ReadSeekCloser
		buf []byte
	}{{in, want}, {old, got}} {
		if _, err := r.f.Seek(offset-n, io.SeekStart); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(r.f, r.buf); err != nil {
			return 0, err
		}
	}
	if !bytes.Equal(want, got) {
		return 0, nil
	}
	return offset, nil
}

func (q *Queue) writeFile(ctx context.Context, j *job, it *item, part string, resume bool) (err error) {
	in, err := j.Src.Open(ctx, it.from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	var offset int64
	if resume {
		if offset, err = resumeOffset(ctx, j, it, part, in); err != nil {
			return err
		}
	}
	if _, err := in.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	flags := vfs.OpenFlags(0)
	if offset == 0 {
		// Removing first means a symlink at this name is never written through.
		if err := j.Dst.Remove(ctx, part); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		flags = vfs.Exclusive
	} else {
		// An earlier attempt may have left it read-only.
		q.warn(part, j.Dst.Chmod(ctx, part, 0o600))
	}
	out, err := j.Dst.Create(ctx, part, flags)
	if err != nil {
		return err
	}
	open := true
	defer func() {
		if open {
			_ = out.Close()
		}
	}()
	if _, err := out.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	// Keeps the data private until the final permissions are set.
	q.warn(part, j.Dst.Chmod(ctx, part, 0o600))

	it.bytes.Store(offset)
	meter := func(n int) error {
		it.bytes.Add(int64(n))
		return q.gate(ctx, j, it)
	}
	sent, err := stream(ctx, out, in, it.entry.Size-offset, meter)
	if err != nil {
		return fmt.Errorf("copy %s to %s: %w", it.from, it.to, err)
	}
	open = false
	if err := out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", part, err)
	}
	written, err := j.Dst.Lstat(ctx, part)
	if err != nil {
		return err
	}
	if written.Size != offset+sent {
		return fmt.Errorf("%s: %w", part, ErrVerify)
	}
	q.attributes(ctx, j, it.entry, part, 0o644)
	return ctx.Err()
}

func (q *Queue) warn(p string, err error) {
	if err != nil {
		q.cfg.Log.Warn("attribute not preserved", "item", p, "error", err)
	}
}

// attributes sets times before permissions, which may make the item read-only.
func (q *Queue) attributes(ctx context.Context, j *job, e vfs.Entry, p string, fallback fs.FileMode) {
	if j.Options.PreserveMTime {
		q.warn(p, j.Dst.Chtimes(ctx, p, e.ModTime, e.ModTime))
	}
	perm := fallback
	// Windows reports files as 0666, which must not reach a server.
	fromWindows := j.Src.Kind() == vfs.Local && windowsLocal
	if j.Options.PreservePermissions && !fromWindows {
		perm = e.Mode.Perm()
	}
	q.warn(p, j.Dst.Chmod(ctx, p, perm))
}

type meteredReader struct {
	ctx   context.Context
	r     io.Reader
	size  int64
	meter func(int) error
	total *int64
}

func (r meteredReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	*r.total += int64(n)
	if merr := r.meter(n); merr != nil {
		return n, merr
	}
	return n, err
}

// Size lets the SFTP client choose how many writes to run concurrently.
func (r meteredReader) Size() int64 { return r.size }

type meteredWriter struct {
	ctx   context.Context
	w     io.Writer
	meter func(int) error
	total *int64
}

func (w meteredWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.w.Write(p)
	*w.total += int64(n)
	if merr := w.meter(n); merr != nil && err == nil {
		err = merr
	}
	return n, err
}

// stream keeps the concurrent transfer of whichever side is SFTP; with SFTP on
// both sides a pipe joins the two without buffering the file. It returns the
// number of bytes handed to the destination.
func stream(ctx context.Context, out io.Writer, in io.Reader, size int64, meter func(int) error) (int64, error) {
	writerTo, concurrentRead := in.(io.WriterTo)
	readerFrom, concurrentWrite := out.(io.ReaderFrom)
	// *os.File implements both interfaces without sending concurrent requests.
	concurrentRead = concurrentRead && !isOSFile(in)
	concurrentWrite = concurrentWrite && !isOSFile(out)

	var sent int64
	reader := func(r io.Reader) meteredReader { return meteredReader{ctx, r, size, meter, &sent} }
	writer := meteredWriter{ctx, out, meter, &sent}

	var err error
	switch {
	case concurrentRead && concurrentWrite:
		pr, pw := io.Pipe()
		done := make(chan error, 1)
		go func() {
			_, err := writerTo.WriteTo(pw)
			pw.CloseWithError(err)
			done <- err
		}()
		_, err = readerFrom.ReadFrom(reader(pr))
		pr.CloseWithError(err)
		if rerr := <-done; err == nil {
			err = rerr
		}
	case concurrentWrite:
		_, err = readerFrom.ReadFrom(reader(in))
	case concurrentRead:
		_, err = writerTo.WriteTo(writer)
	default:
		// The wrapper hides ReadFrom, which would bypass the meter's buffer.
		_, err = io.Copy(struct{ io.Writer }{out}, reader(in))
	}
	return sent, err
}

func isOSFile(v any) bool {
	_, ok := v.(*os.File)
	return ok
}
