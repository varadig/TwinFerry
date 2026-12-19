package vfs

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHSource hands out a live SSH client, redialing when the old one died.
type SSHSource interface {
	SSH(ctx context.Context) (*ssh.Client, error)
}

// RemoteHost is implemented by backends that allow running commands on their host.
type RemoteHost interface {
	SSHSource
}

type sftpFS struct {
	src SSHSource
	id  string

	mu     sync.Mutex
	ssh    *ssh.Client
	client *sftp.Client
	dead   chan struct{}
}

// NewSFTP returns the file system of an SFTP server. Closing it leaves the SSH
// connection to its owner.
func NewSFTP(src SSHSource, id string) FS {
	return &sftpFS{src: src, id: id}
}

func (s *sftpFS) ID() string { return s.id }
func (s *sftpFS) Kind() Kind { return SFTP }

func (s *sftpFS) Join(elem ...string) string { return path.Join(elem...) }

func (s *sftpFS) SSH(ctx context.Context) (*ssh.Client, error) { return s.src.SSH(ctx) }

func (s *sftpFS) session(ctx context.Context) (*sftp.Client, error) {
	sc, err := s.src.SSH(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil && s.ssh == sc {
		select {
		case <-s.dead:
		default:
			return s.client, nil
		}
	}
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
	}
	c, err := await(ctx, func() (*sftp.Client, error) {
		return sftp.NewClient(sc,
			sftp.UseConcurrentReads(true),
			sftp.UseConcurrentWrites(true),
			sftp.MaxConcurrentRequestsPerFile(64))
	}, func(c *sftp.Client) { _ = c.Close() })
	if err != nil {
		return nil, fmt.Errorf("start sftp on %s: %w", s.id, err)
	}
	dead := make(chan struct{})
	go func() {
		_ = c.Wait()
		close(dead)
	}()
	s.ssh, s.client, s.dead = sc, c, dead
	return c, nil
}

func (s *sftpFS) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil
	}
	err := s.client.Close()
	s.client = nil
	return err
}

func query[T any](ctx context.Context, s *sftpFS, op, p string, fn func(*sftp.Client) (T, error), discard func(T)) (T, error) {
	var zero T
	c, err := s.session(ctx)
	if err != nil {
		return zero, err
	}
	v, err := await(ctx, func() (T, error) { return fn(c) }, discard)
	if err != nil {
		return zero, fmt.Errorf("%s %s on %s: %w", op, p, s.id, err)
	}
	return v, nil
}

func (s *sftpFS) do(ctx context.Context, op, p string, fn func(*sftp.Client) error) error {
	_, err := query(ctx, s, op, p, func(c *sftp.Client) (struct{}, error) {
		return struct{}{}, fn(c)
	}, nil)
	return err
}

func (s *sftpFS) List(ctx context.Context, dir string) ([]Entry, error) {
	return query(ctx, s, "list", dir, func(c *sftp.Client) ([]Entry, error) {
		infos, err := c.ReadDirContext(ctx, dir)
		if err != nil {
			return nil, err
		}
		entries := make([]Entry, 0, len(infos))
		for _, info := range infos {
			if !plainName(info.Name()) {
				continue
			}
			e := entryFromInfo(info.Name(), info)
			if e.IsLink {
				e.LinkTarget, _ = c.ReadLink(path.Join(dir, e.Name))
			}
			entries = append(entries, e)
		}
		return entries, nil
	}, nil)
}

func (s *sftpFS) Stat(ctx context.Context, p string) (Entry, error) {
	return query(ctx, s, "stat", p, func(c *sftp.Client) (Entry, error) {
		info, err := c.Stat(p)
		if err != nil {
			return Entry{}, err
		}
		return entryFromInfo(path.Base(p), info), nil
	}, nil)
}

func (s *sftpFS) Lstat(ctx context.Context, p string) (Entry, error) {
	return query(ctx, s, "stat", p, func(c *sftp.Client) (Entry, error) {
		info, err := c.Lstat(p)
		if err != nil {
			return Entry{}, err
		}
		e := entryFromInfo(path.Base(p), info)
		if e.IsLink {
			e.LinkTarget, _ = c.ReadLink(p)
		}
		return e, nil
	}, nil)
}

func closeFile(f *sftp.File) { _ = f.Close() }

func (s *sftpFS) Open(ctx context.Context, p string) (ReadSeekCloser, error) {
	f, err := query(ctx, s, "open", p, func(c *sftp.Client) (*sftp.File, error) { return c.Open(p) }, closeFile)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (s *sftpFS) Create(ctx context.Context, p string, flags OpenFlags) (WriteSeekCloser, error) {
	mode := os.O_WRONLY | os.O_CREATE
	if flags&Truncate != 0 {
		mode |= os.O_TRUNC
	}
	if flags&Exclusive != 0 {
		mode |= os.O_EXCL
	}
	f, err := query(ctx, s, "create", p, func(c *sftp.Client) (*sftp.File, error) { return c.OpenFile(p, mode) }, closeFile)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (s *sftpFS) Mkdir(ctx context.Context, p string, perm fs.FileMode) error {
	return s.do(ctx, "mkdir", p, func(c *sftp.Client) error {
		if err := c.Mkdir(p); err != nil {
			return err
		}
		return c.Chmod(p, perm)
	})
}

func (s *sftpFS) MkdirAll(ctx context.Context, p string, perm fs.FileMode) error {
	return s.do(ctx, "mkdir", p, func(c *sftp.Client) error {
		_, statErr := c.Stat(p)
		if err := c.MkdirAll(p); err != nil || statErr == nil {
			return err
		}
		return c.Chmod(p, perm)
	})
}

func (s *sftpFS) Remove(ctx context.Context, p string) error {
	return s.do(ctx, "remove", p, func(c *sftp.Client) error { return c.Remove(p) })
}

func (s *sftpFS) RemoveAll(ctx context.Context, p string) error {
	e, err := s.Lstat(ctx, p)
	if err != nil {
		return err
	}
	if !e.IsDir {
		return s.Remove(ctx, p)
	}
	children, err := s.List(ctx, p)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := s.RemoveAll(ctx, path.Join(p, child.Name)); err != nil {
			return err
		}
	}
	return s.do(ctx, "remove", p, func(c *sftp.Client) error { return c.RemoveDirectory(p) })
}

func (s *sftpFS) Rename(ctx context.Context, from, to string) error {
	return s.do(ctx, "rename", from, func(c *sftp.Client) error {
		if _, ok := c.HasExtension("posix-rename@openssh.com"); ok {
			return c.PosixRename(from, to)
		}
		return c.Rename(from, to)
	})
}

func (s *sftpFS) Chmod(ctx context.Context, p string, m fs.FileMode) error {
	return s.do(ctx, "chmod", p, func(c *sftp.Client) error { return c.Chmod(p, m) })
}

func (s *sftpFS) Chtimes(ctx context.Context, p string, atime, mtime time.Time) error {
	return s.do(ctx, "set times of", p, func(c *sftp.Client) error { return c.Chtimes(p, atime, mtime) })
}

func (s *sftpFS) Readlink(ctx context.Context, p string) (string, error) {
	return query(ctx, s, "read link", p, func(c *sftp.Client) (string, error) { return c.ReadLink(p) }, nil)
}

func (s *sftpFS) Symlink(ctx context.Context, target, link string) error {
	return s.do(ctx, "symlink", link, func(c *sftp.Client) error { return c.Symlink(target, link) })
}

func (s *sftpFS) Home(ctx context.Context) (string, error) {
	return query(ctx, s, "resolve", "home", func(c *sftp.Client) (string, error) { return c.Getwd() }, nil)
}
