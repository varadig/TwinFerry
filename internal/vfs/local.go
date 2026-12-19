package vfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type localFS struct{}

// NewLocal returns the file system of this machine.
func NewLocal() FS { return localFS{} }

func (localFS) ID() string   { return "local" }
func (localFS) Kind() Kind   { return Local }
func (localFS) Close() error { return nil }

func (localFS) Join(elem ...string) string { return filepath.Join(elem...) }

func (localFS) List(ctx context.Context, dir string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := item.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", dir, err)
		}
		e := entryFromInfo(item.Name(), info)
		if e.IsLink {
			// An unreadable target only leaves the field empty.
			e.LinkTarget, _ = os.Readlink(filepath.Join(dir, e.Name))
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func (localFS) Stat(ctx context.Context, p string) (Entry, error) {
	return localStat(ctx, p, os.Stat)
}

func (localFS) Lstat(ctx context.Context, p string) (Entry, error) {
	return localStat(ctx, p, os.Lstat)
}

func localStat(ctx context.Context, p string, stat func(string) (fs.FileInfo, error)) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	info, err := stat(p)
	if err != nil {
		return Entry{}, err
	}
	e := entryFromInfo(filepath.Base(p), info)
	if e.IsLink {
		e.LinkTarget, _ = os.Readlink(p)
	}
	return e, nil
}

func (localFS) Open(ctx context.Context, p string) (ReadSeekCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (localFS) Create(ctx context.Context, p string, flags OpenFlags) (WriteSeekCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mode := os.O_WRONLY | os.O_CREATE
	if flags&Truncate != 0 {
		mode |= os.O_TRUNC
	}
	if flags&Exclusive != 0 {
		mode |= os.O_EXCL
	}
	f, err := os.OpenFile(p, mode, 0o600)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func localDo(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

func (localFS) Mkdir(ctx context.Context, p string, perm fs.FileMode) error {
	return localDo(ctx, func() error { return os.Mkdir(p, perm) })
}

func (localFS) MkdirAll(ctx context.Context, p string, perm fs.FileMode) error {
	return localDo(ctx, func() error { return os.MkdirAll(p, perm) })
}

func (localFS) Remove(ctx context.Context, p string) error {
	return localDo(ctx, func() error { return os.Remove(p) })
}

func (localFS) RemoveAll(ctx context.Context, p string) error {
	return localDo(ctx, func() error { return os.RemoveAll(p) })
}

func (localFS) Rename(ctx context.Context, from, to string) error {
	return localDo(ctx, func() error { return os.Rename(from, to) })
}

func (localFS) Chmod(ctx context.Context, p string, m fs.FileMode) error {
	return localDo(ctx, func() error { return os.Chmod(p, m) })
}

func (localFS) Chtimes(ctx context.Context, p string, atime, mtime time.Time) error {
	return localDo(ctx, func() error { return os.Chtimes(p, atime, mtime) })
}

func (localFS) Readlink(ctx context.Context, p string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return os.Readlink(p)
}

func (localFS) Symlink(ctx context.Context, target, link string) error {
	return localDo(ctx, func() error { return os.Symlink(target, link) })
}

func (localFS) Home(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return os.UserHomeDir()
}
