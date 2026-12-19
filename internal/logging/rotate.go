package logging

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
)

// rotatingFile keeps path plus up to files-1 numbered backups.
type rotatingFile struct {
	path    string
	maxSize int64
	files   int

	mu     sync.Mutex
	f      *os.File
	size   int64
	closed bool
}

func openRotating(path string, maxSize int64, files int) (*rotatingFile, error) {
	r := &rotatingFile{path: path, maxSize: maxSize, files: files}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *rotatingFile) open() error {
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open log %s: %w", r.path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("stat log %s: %w", r.path, err)
	}
	r.f, r.size = f, info.Size()
	return nil
}

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, fs.ErrClosed
	}
	if r.f != nil && r.size > 0 && r.size+int64(len(p)) > r.maxSize {
		r.rotate()
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// rotate is best effort: on Windows a rename fails while another instance has
// the file open, and logging must go on in that case.
func (r *rotatingFile) rotate() {
	_ = r.f.Close()
	r.f = nil
	backup := func(i int) string {
		if i == 0 {
			return r.path
		}
		return fmt.Sprintf("%s.%d", r.path, i)
	}
	for i := r.files - 2; i >= 0; i-- {
		err := os.Rename(backup(i), backup(i+1))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return
		}
	}
}

func (r *rotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
