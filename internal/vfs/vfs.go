// Package vfs defines the file system abstraction and its local and SFTP backends.
package vfs

import (
	"context"
	"io"
	"io/fs"
	"strings"
	"time"
)

// Kind tells the backends apart.
type Kind int

const (
	Local Kind = iota
	SFTP
)

// OpenFlags modifies Create. Without flags an existing file is opened for
// writing and keeps its content, which resuming relies on.
type OpenFlags int

const (
	Truncate OpenFlags = 1 << iota
	Exclusive
)

type ReadSeekCloser = io.ReadSeekCloser

type WriteSeekCloser interface {
	io.Writer
	io.Seeker
	io.Closer
}

// Entry describes one directory entry.
type Entry struct {
	Name       string
	Size       int64
	Mode       fs.FileMode
	ModTime    time.Time
	IsDir      bool
	IsLink     bool
	LinkTarget string
}

// FS is one side of a pane: the local machine or an SFTP server.
type FS interface {
	ID() string
	Kind() Kind
	List(ctx context.Context, dir string) ([]Entry, error)
	Stat(ctx context.Context, p string) (Entry, error)
	Lstat(ctx context.Context, p string) (Entry, error)
	Open(ctx context.Context, p string) (ReadSeekCloser, error)
	Create(ctx context.Context, p string, flags OpenFlags) (WriteSeekCloser, error)
	Mkdir(ctx context.Context, p string, perm fs.FileMode) error
	MkdirAll(ctx context.Context, p string, perm fs.FileMode) error
	Remove(ctx context.Context, p string) error
	RemoveAll(ctx context.Context, p string) error
	Rename(ctx context.Context, from, to string) error
	Chmod(ctx context.Context, p string, m fs.FileMode) error
	Chtimes(ctx context.Context, p string, atime, mtime time.Time) error
	Readlink(ctx context.Context, p string) (string, error)
	Symlink(ctx context.Context, target, link string) error
	Join(elem ...string) string
	Home(ctx context.Context) (string, error)
	Close() error
}

func entryFromInfo(name string, info fs.FileInfo) Entry {
	return Entry{
		Name:    name,
		Size:    info.Size(),
		Mode:    info.Mode(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		IsLink:  info.Mode()&fs.ModeSymlink != 0,
	}
}

// plainName reports whether a name returned by a server stays inside its directory.
func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// await returns as soon as ctx is done; fn keeps running in the background and
// discard releases whatever it produces afterwards.
func await[T any](ctx context.Context, fn func() (T, error), discard func(T)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	type result struct {
		v   T
		err error
	}
	ch := make(chan result)
	go func() {
		v, err := fn()
		select {
		case ch <- result{v, err}:
		case <-ctx.Done():
			if err == nil && discard != nil {
				discard(v)
			}
		}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
