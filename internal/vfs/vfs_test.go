package vfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/varadig/TwinFerry/internal/testutil"
)

type staticSSH struct{ c *ssh.Client }

func (s staticSSH) SSH(context.Context) (*ssh.Client, error) { return s.c, nil }

func TestBackends(t *testing.T) {
	srv := testutil.Start(t)
	c, err := ssh.Dial("tcp", srv.Addr(), &ssh.ClientConfig{
		User:            testutil.User,
		Auth:            []ssh.AuthMethod{ssh.Password(testutil.Password)},
		HostKeyCallback: ssh.FixedHostKey(srv.HostKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	backends := []struct {
		name string
		fsys FS
		root func(string) string
	}{
		{"local", NewLocal(), func(p string) string { return p }},
		{"sftp", NewSFTP(staticSSH{c}, "sftp://test"), testutil.RemotePath},
	}
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			f := b.fsys
			defer func() { _ = f.Close() }()
			root := b.root(t.TempDir())
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			deep := f.Join(root, "a", "b")
			must(f.MkdirAll(ctx, deep, 0o700))
			must(f.MkdirAll(ctx, deep, 0o700))
			must(f.Mkdir(ctx, f.Join(root, "c"), 0o700))

			file := f.Join(deep, "file")
			w, err := f.Create(ctx, file, Exclusive)
			must(err)
			_, err = w.Write([]byte("hello world"))
			must(err)
			must(w.Close())
			if _, err := f.Create(ctx, file, Exclusive); err == nil {
				t.Fatal("exclusive create replaced a file")
			}
			w, err = f.Create(ctx, file, 0)
			must(err)
			_, err = w.Seek(6, io.SeekStart)
			must(err)
			_, err = w.Write([]byte("there"))
			must(err)
			must(w.Close())

			r, err := f.Open(ctx, file)
			must(err)
			data, err := io.ReadAll(r)
			must(err)
			must(r.Close())
			if string(data) != "hello there" {
				t.Fatalf("content = %q", data)
			}

			other := f.Join(deep, "other")
			w, err = f.Create(ctx, other, Truncate)
			must(err)
			must(w.Close())
			must(f.Rename(ctx, file, other))
			e, err := f.Stat(ctx, other)
			must(err)
			if e.Name != "other" || e.Size != 11 || e.IsDir {
				t.Fatalf("entry = %+v", e)
			}
			if _, err := f.Lstat(ctx, file); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("err = %v", err)
			}

			entries, err := f.List(ctx, root)
			must(err)
			if len(entries) != 2 || !entries[0].IsDir {
				t.Fatalf("entries = %+v", entries)
			}

			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := f.List(canceled, root); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}

			must(f.Remove(ctx, other))
			must(f.RemoveAll(ctx, f.Join(root, "a")))
			entries, err = f.List(ctx, root)
			must(err)
			if len(entries) != 1 {
				t.Fatalf("entries = %+v", entries)
			}
			home, err := f.Home(ctx)
			must(err)
			if home == "" || (b.name == "local" && !filepath.IsAbs(home)) {
				t.Fatalf("home = %q", home)
			}
		})
	}
}
