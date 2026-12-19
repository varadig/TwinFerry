package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/testutil"
	"github.com/varadig/TwinFerry/internal/vfs"
)

type staticSSH struct{ c *ssh.Client }

func (s staticSSH) SSH(context.Context) (*ssh.Client, error) { return s.c, nil }

func remoteFS(t *testing.T, id string) vfs.FS {
	t.Helper()
	srv := testutil.Start(t)
	c, err := ssh.Dial("tcp", srv.Addr(), &ssh.ClientConfig{
		User:            testutil.User,
		Auth:            []ssh.AuthMethod{ssh.Password(testutil.Password)},
		HostKeyCallback: ssh.FixedHostKey(srv.HostKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	f := vfs.NewSFTP(staticSSH{c}, id)
	t.Cleanup(func() {
		_ = f.Close()
		_ = c.Close()
	})
	return f
}

var mtime = time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)

func defaults() Options {
	return Options{
		Recursive: true, Conflict: config.ConflictAsk, Symlinks: config.SymlinkAsLink,
		PreserveMTime: true, PreservePermissions: true,
	}
}

func newQueue(t *testing.T, cfg Config) *Queue {
	t.Helper()
	if cfg.RetryDelays == nil {
		cfg.RetryDelays = []time.Duration{10 * time.Millisecond, 50 * time.Millisecond, 200 * time.Millisecond}
	}
	q := NewQueue(context.Background(), cfg)
	t.Cleanup(q.Close)
	return q
}

func wait(t *testing.T, q *Queue, id int) Summary {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := q.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func run(t *testing.T, cfg Config, src vfs.FS, from string, dst vfs.FS, to string, o Options) Summary {
	t.Helper()
	q := newQueue(t, cfg)
	return wait(t, q, q.Add(Job{Src: src, Dst: dst, Items: []Pair{{from, to}}, Options: o}))
}

func put(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return path
}

func expect(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: %d bytes differ from the expected %d", path, len(got), len(want))
	}
}

func expectAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s exists (%v)", path, err)
	}
}

func random(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func makeTree(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "tree")
	files := map[string][]byte{"big.bin": random(t, 3<<20+17), "empty": {}, "sub/-dash name.txt": []byte("hello")}
	for name, data := range files {
		put(t, filepath.Join(root, filepath.FromSlash(name)), data)
	}
	if err := os.Chtimes(filepath.Join(root, "sub"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return root, files
}

func checkTree(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for name, want := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		expect(t, p, want)
		info, err := os.Stat(p)
		if err != nil || !info.ModTime().Equal(mtime) {
			t.Fatalf("%s mtime = %v, %v", name, info.ModTime(), err)
		}
	}
	info, err := os.Stat(filepath.Join(root, "sub"))
	if err != nil || !info.ModTime().Equal(mtime) {
		t.Fatalf("directory mtime = %v, %v", info.ModTime(), err)
	}
	err = filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if filepath.Ext(p) == ".part" {
			t.Fatalf("partial file left: %s", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlan(t *testing.T) {
	local := vfs.NewLocal()
	a, b := vfs.NewSFTP(nil, "sftp://a"), vfs.NewSFTP(nil, "sftp://b")
	tests := []struct {
		src, dst vfs.FS
		move     bool
		want     Strategy
	}{
		{local, local, false, StrategyLocal},
		{local, a, false, StrategyLocal},
		{a, local, false, StrategyLocal},
		{a, a, false, StrategyRelay},
		{a, b, false, StrategyRelay},
		{local, local, true, StrategyRename},
		{a, a, true, StrategyRename},
		{a, b, true, StrategyRelay},
		{a, local, true, StrategyLocal},
	}
	for _, tt := range tests {
		if got := Plan(tt.src, tt.dst, tt.move); got != tt.want {
			t.Errorf("Plan(%s, %s, %v) = %s, want %s", tt.src.ID(), tt.dst.ID(), tt.move, got, tt.want)
		}
	}
}

func TestCopyTree(t *testing.T) {
	src, files := makeTree(t)
	hostA, hostB := t.TempDir(), t.TempDir()
	local, a, b := vfs.NewLocal(), remoteFS(t, "sftp://a"), remoteFS(t, "sftp://b")
	back := filepath.Join(t.TempDir(), "back")

	// Relay must not spool to disk.
	tmp := t.TempDir()
	for _, env := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(env, tmp)
	}

	remote := func(dir, name string) string { return testutil.RemotePath(filepath.Join(dir, name)) }
	steps := []struct {
		name     string
		src      vfs.FS
		from     string
		dst      vfs.FS
		to       string
		realDest string
	}{
		{"upload", local, src, a, remote(hostA, "t"), filepath.Join(hostA, "t")},
		{"relay", a, remote(hostA, "t"), b, remote(hostB, "t"), filepath.Join(hostB, "t")},
		{"same host", b, remote(hostB, "t"), b, remote(hostB, "u"), filepath.Join(hostB, "u")},
		{"download", b, remote(hostB, "u"), local, back, back},
		{"local", local, back, local, back + "2", back + "2"},
	}
	for _, s := range steps {
		r := run(t, Config{}, s.src, s.from, s.dst, s.to, defaults())
		if r.Failed != 0 || r.Done != 5 {
			t.Fatalf("%s: %+v", s.name, r)
		}
		checkTree(t, s.realDest, files)
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("temp dir used: %v %v", entries, err)
	}
}

func TestRefusals(t *testing.T) {
	dir := t.TempDir()
	a := put(t, filepath.Join(dir, "a"), []byte("new"))
	b := put(t, filepath.Join(dir, "b"), []byte("old"))
	sub := filepath.Join(dir, "sub")
	put(t, filepath.Join(sub, "f"), nil)
	local := vfs.NewLocal()
	tests := []struct {
		name      string
		from, to  string
		recursive bool
		want      error
	}{
		{"existing file", a, b, false, ErrExists},
		{"same file", a, a, false, ErrSameFile},
		{"directory without -r", sub, filepath.Join(dir, "x"), false, ErrIsDir},
		{"into itself", sub, filepath.Join(sub, "x"), true, ErrIntoSelf},
		{"directory onto file", sub, b, true, ErrExists},
		{"file onto directory", a, sub, false, ErrExists},
		{"missing source", filepath.Join(dir, "none"), filepath.Join(dir, "y"), false, fs.ErrNotExist},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, Config{}, local, tt.from, local, tt.to, Options{Recursive: tt.recursive})
			if r.Failed != 1 || r.Done != 0 || !errors.Is(r.Failures[0].Err, tt.want) {
				t.Fatalf("summary %+v", r)
			}
		})
	}
	expect(t, b, []byte("old"))
}

func TestConflictPolicies(t *testing.T) {
	newer, older := mtime.Add(time.Hour), mtime.Add(-time.Hour)
	tests := []struct {
		name     string
		policy   config.ConflictPolicy
		content  string // of the existing file
		modified time.Time
		want     string
		skipped  bool
		renamed  string
	}{
		{"overwrite", config.ConflictOverwrite, "old", newer, "source", false, ""},
		{"skip", config.ConflictSkip, "old", older, "old", true, ""},
		{"newer replaces older", config.ConflictOverwriteIfNewer, "old", older, "source", false, ""},
		{"newer keeps newer", config.ConflictOverwriteIfNewer, "old", newer, "old", true, ""},
		{"newer keeps equal", config.ConflictOverwriteIfNewer, "old", mtime, "old", true, ""},
		{"size differs", config.ConflictOverwriteIfSizeDiffs, "old", newer, "source", false, ""},
		{"size equal", config.ConflictOverwriteIfSizeDiffs, "000000", older, "000000", true, ""},
		{"resume leaves finished file", config.ConflictResume, "old", older, "old", true, ""},
		{"rename", config.ConflictRename, "old", older, "old", false, "f (2).tar"},
	}
	for _, backend := range []string{"local", "sftp"} {
		for _, tt := range tests {
			t.Run(backend+"/"+tt.name, func(t *testing.T) {
				dir := t.TempDir()
				from := put(t, filepath.Join(dir, "src"), []byte("source"))
				to := put(t, filepath.Join(dir, "out", "f.tar"), []byte(tt.content))
				put(t, filepath.Join(dir, "out", "f (1).tar"), nil)
				if err := os.Chtimes(to, tt.modified, tt.modified); err != nil {
					t.Fatal(err)
				}
				dst, target := vfs.NewLocal(), to
				if backend == "sftp" {
					dst, target = remoteFS(t, "sftp://a"), testutil.RemotePath(to)
				}
				o := defaults()
				o.Conflict = tt.policy
				r := run(t, Config{}, vfs.NewLocal(), from, dst, target, o)
				if r.Failed != 0 || (r.Skipped == 1) != tt.skipped {
					t.Fatalf("summary %+v", r)
				}
				expect(t, to, []byte(tt.want))
				if tt.renamed != "" {
					expect(t, filepath.Join(dir, "out", tt.renamed), []byte("source"))
				}
			})
		}
	}
}

func TestAskAndApplyToAll(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	var pairs []Pair
	for _, name := range []string{"a", "b", "c"} {
		pairs = append(pairs, Pair{
			put(t, filepath.Join(src, name), []byte("new")),
			put(t, filepath.Join(dst, name), []byte("old")),
		})
	}
	for _, all := range []bool{false, true} {
		var asked atomic.Int32
		q := newQueue(t, Config{Resolve: func(context.Context, Conflict) (Resolution, error) {
			asked.Add(1)
			return Resolution{Policy: config.ConflictSkip, ApplyToAll: all}, nil
		}})
		r := wait(t, q, q.Add(Job{Src: vfs.NewLocal(), Dst: vfs.NewLocal(), Items: pairs, Options: defaults()}))
		want := int32(3)
		if all {
			want = 1
		}
		if r.Skipped != 3 || asked.Load() != want {
			t.Fatalf("all=%v: asked %d, %+v", all, asked.Load(), r)
		}
	}
}

func TestSameDestinationTwice(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "out")
	q := newQueue(t, Config{})
	o := defaults()
	o.Conflict = config.ConflictRename
	var pairs []Pair
	for _, name := range []string{"a", "b", "c", "d"} {
		pairs = append(pairs, Pair{put(t, filepath.Join(dir, name), random(t, 1<<18)), to})
	}
	r := wait(t, q, q.Add(Job{Src: vfs.NewLocal(), Dst: vfs.NewLocal(), Items: pairs, Options: o}))
	if r.Done != 4 || r.Failed != 0 {
		t.Fatalf("summary %+v", r)
	}
	// The reserved names must be free again for later jobs.
	o.Conflict = config.ConflictOverwrite
	r = wait(t, q, q.Add(Job{Src: vfs.NewLocal(), Dst: vfs.NewLocal(), Items: []Pair{{pairs[0].From, to + " (1)"}}, Options: o}))
	if r.Done != 1 {
		t.Fatalf("summary %+v", r)
	}
	for _, name := range []string{"out", "out (1)", "out (2)", "out (3)"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMove(t *testing.T) {
	a := remoteFS(t, "sftp://a")
	b := remoteFS(t, "sftp://b")
	local := vfs.NewLocal()
	tests := []struct {
		name   string
		src    vfs.FS
		dst    vfs.FS
		remote [2]bool
	}{
		{"local rename", local, local, [2]bool{}},
		{"same server rename", a, a, [2]bool{true, true}},
		{"between servers", a, b, [2]bool{true, true}},
		{"download", a, local, [2]bool{true, false}},
	}
	path := func(remote bool, p string) string {
		if remote {
			return testutil.RemotePath(p)
		}
		return p
	}
	for _, tt := range tests {
		for _, merge := range []bool{false, true} {
			name := tt.name
			if merge {
				name += " merged"
			}
			t.Run(name, func(t *testing.T) {
				src, files := makeTree(t)
				out := filepath.Join(t.TempDir(), "moved")
				o := defaults()
				o.Move = true
				want := 5
				if merge {
					put(t, filepath.Join(out, "sub", "kept"), nil)
					put(t, filepath.Join(out, "empty"), []byte("previous"))
					o.Conflict = config.ConflictSkip
					want = 4
				}
				r := run(t, Config{}, tt.src, path(tt.remote[0], src), tt.dst, path(tt.remote[1], out), o)
				if r.Failed != 0 {
					t.Fatalf("summary %+v", r)
				}
				if !merge {
					checkTree(t, out, files)
					expectAbsent(t, src)
					return
				}
				if r.Skipped != 1 || r.Done < 2 || r.Done > want {
					t.Fatalf("summary %+v", r)
				}
				// The skipped file and its directory stay at the source.
				expect(t, filepath.Join(src, "empty"), []byte{})
				expect(t, filepath.Join(out, "empty"), []byte("previous"))
				expect(t, filepath.Join(out, "big.bin"), files["big.bin"])
				expect(t, filepath.Join(out, "sub", "-dash name.txt"), []byte("hello"))
				expectAbsent(t, filepath.Join(src, "sub"))
				expectAbsent(t, filepath.Join(src, "big.bin"))
			})
		}
	}
}

func TestResume(t *testing.T) {
	data := random(t, 6<<20+5)
	corrupt := bytes.Clone(data[:5<<20])
	corrupt[len(corrupt)-1] ^= 1
	sftpTail := bytes.Clone(data[:5<<20])
	// Within the last megabytes, where interrupted concurrent writes leave holes.
	clear(sftpTail[3<<20 : 3<<20+100])
	tests := []struct {
		name string
		part []byte
	}{
		{"valid prefix", data[:5<<20]},
		{"complete", data},
		{"short", data[:10]},
		{"wrong content", corrupt},
		{"longer than source", append(bytes.Clone(data), 1, 2, 3)},
		{"hole near the end", sftpTail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			from := put(t, filepath.Join(dir, "src"), data)
			to := filepath.Join(dir, "out")
			put(t, to+partSuffix, tt.part)
			o := defaults()
			o.Conflict = config.ConflictResume
			r := run(t, Config{}, vfs.NewLocal(), from, remoteFS(t, "sftp://a"), testutil.RemotePath(to), o)
			if r.Done != 1 {
				t.Fatalf("summary %+v", r)
			}
			expect(t, to, data)
			expectAbsent(t, to+partSuffix)
		})
	}
}

// hookFS calls hook on every read of an opened file.
type hookFS struct {
	vfs.FS
	hook func(offset int64) error
}

type hookFile struct {
	vfs.ReadSeekCloser
	hook   func(int64) error
	offset int64
}

func (f *hookFile) Seek(off int64, whence int) (int64, error) {
	n, err := f.ReadSeekCloser.Seek(off, whence)
	f.offset = n
	return n, err
}

func (f *hookFile) Read(p []byte) (int, error) {
	if err := f.hook(f.offset); err != nil {
		return 0, err
	}
	n, err := f.ReadSeekCloser.Read(p)
	f.offset += int64(n)
	return n, err
}

func (h hookFS) Open(ctx context.Context, p string) (vfs.ReadSeekCloser, error) {
	f, err := h.FS.Open(ctx, p)
	if err != nil {
		return nil, err
	}
	return &hookFile{ReadSeekCloser: f, hook: h.hook}, nil
}

func TestRetry(t *testing.T) {
	data := random(t, 1<<20)
	tests := []struct {
		name      string
		err       error
		failures  int
		wantDone  bool
		wantTries int
	}{
		{"transient once", io.ErrUnexpectedEOF, 1, true, 2},
		{"transient always", io.ErrUnexpectedEOF, 100, false, 4},
		{"permission", fs.ErrPermission, 100, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			from := put(t, filepath.Join(dir, "src"), data)
			to := filepath.Join(dir, "out")
			tries := 0
			failedThisTry := false
			src := hookFS{vfs.NewLocal(), func(offset int64) error {
				if offset == 0 {
					tries++
					failedThisTry = false
				}
				// Fails after the first block, so there is something to clean up.
				if offset > 0 && tries <= tt.failures && !failedThisTry {
					failedThisTry = true
					return tt.err
				}
				return nil
			}}
			q := newQueue(t, Config{})
			id := q.Add(Job{Src: src, Dst: vfs.NewLocal(), Items: []Pair{{from, to}}, Options: defaults()})
			r := wait(t, q, id)
			if tries != tt.wantTries {
				t.Fatalf("tries = %d", tries)
			}
			expectAbsent(t, to+partSuffix)
			if tt.wantDone {
				if r.Done != 1 {
					t.Fatalf("summary %+v", r)
				}
				expect(t, to, data)
				return
			}
			if r.Failed != 1 || !errors.Is(r.Failures[0].Err, tt.err) {
				t.Fatalf("summary %+v", r)
			}
			expectAbsent(t, to)
		})
	}
}

func TestReconnectDuringCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	srv := testutil.Start(t)
	log := slog.New(slog.DiscardHandler)
	hostKeys := conn.NewHostKeys(filepath.Join(home, "known_hosts"), log)
	c := conn.New(conn.Options{
		Host: srv.Host, Port: srv.Port, User: testutil.User, Auth: []config.AuthMethod{config.AuthPassword},
		HostKeys: hostKeys, Prompter: trusting{},
	})
	defer func() { _ = c.Close() }()
	remote := vfs.NewSFTP(c, c.ID())
	defer func() { _ = remote.Close() }()

	data := random(t, 12<<20)
	dir := t.TempDir()
	from := put(t, filepath.Join(dir, "src"), data)
	to := filepath.Join(dir, "out")
	var once sync.Once
	src := hookFS{vfs.NewLocal(), func(offset int64) error {
		if offset > 6<<20 {
			once.Do(srv.Disconnect)
		}
		return nil
	}}
	r := run(t, Config{}, src, from, remote, testutil.RemotePath(to), defaults())
	if r.Done != 1 {
		t.Fatalf("summary %+v", r)
	}
	expect(t, to, data)
	if n := srv.Logins.Load(); n != 2 {
		t.Fatalf("logins = %d", n)
	}
}

type trusting struct{ conn.Prompter }

func (trusting) HostKey(context.Context, conn.HostKeyInfo) (conn.Decision, error) {
	return conn.AcceptOnce, nil
}

func (trusting) Password(context.Context, string) (string, error) { return testutil.Password, nil }

func TestCancel(t *testing.T) {
	for _, keep := range []bool{false, true} {
		dir := t.TempDir()
		from := put(t, filepath.Join(dir, "src"), random(t, 1<<20))
		put(t, filepath.Join(dir, "src2"), nil)
		to := filepath.Join(dir, "out")
		q := newQueue(t, Config{Parallelism: 1})
		var id atomic.Int32
		ready := make(chan struct{})
		src := hookFS{vfs.NewLocal(), func(offset int64) error {
			if offset > 0 {
				<-ready
				q.Cancel(int(id.Load()))
			}
			return nil
		}}
		o := defaults()
		if keep {
			o.Conflict = config.ConflictResume
		}
		id.Store(int32(q.Add(Job{
			Src: src, Dst: vfs.NewLocal(),
			Items:   []Pair{{from, to}, {filepath.Join(dir, "src2"), to + "2"}},
			Options: o,
		})))
		close(ready)
		r := wait(t, q, int(id.Load()))
		if r.Cancelled != 2 || r.Failed != 0 {
			t.Fatalf("summary %+v", r)
		}
		expectAbsent(t, to)
		expectAbsent(t, to+"2")
		if _, err := os.Stat(to + partSuffix); (err == nil) != keep {
			t.Fatalf("keep=%v, part: %v", keep, err)
		}
	}
}

func TestPauseResumeAndEvents(t *testing.T) {
	dir := t.TempDir()
	data := random(t, 1<<20)
	from := put(t, filepath.Join(dir, "src"), data)
	other := put(t, filepath.Join(dir, "other"), []byte("x"))
	to := filepath.Join(dir, "out")

	q := newQueue(t, Config{Parallelism: 1})
	events := q.Events()
	started, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	src := hookFS{vfs.NewLocal(), func(offset int64) error {
		if offset > 0 {
			once.Do(func() {
				close(started)
				<-proceed
			})
		}
		return nil
	}}
	local := vfs.NewLocal()
	paused := q.Add(Job{Src: src, Dst: local, Items: []Pair{{from, to}}, Options: defaults()})

	var mu sync.Mutex
	seen := map[int][]State{}
	collected := make(chan struct{})
	go func() {
		defer close(collected)
		for e := range events {
			if e.ItemID != 0 {
				mu.Lock()
				if s := seen[e.JobID]; len(s) == 0 || s[len(s)-1] != e.State {
					seen[e.JobID] = append(s, e.State)
				}
				mu.Unlock()
			}
		}
	}()

	<-started
	q.Pause(paused)
	close(proceed)
	// The paused job must give its only worker slot to this one.
	second := q.Add(Job{Src: local, Dst: local, Items: []Pair{{other, to + "-other"}}, Options: defaults()})
	if r := wait(t, q, second); r.Done != 1 {
		t.Fatalf("second: %+v", r)
	}
	expectAbsent(t, to)
	q.Resume(paused)
	if r := wait(t, q, paused); r.Done != 1 {
		t.Fatalf("paused: %+v", r)
	}
	expect(t, to, data)

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		s := seen[paused]
		mu.Unlock()
		if len(s) > 0 && s[len(s)-1] == Done {
			want := []State{Queued, Running, Paused, Running, Done}
			if len(s) != len(want) {
				t.Fatalf("states = %v", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("states = %v", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	q.Close()
	<-collected
}

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	var pairs []Pair
	remote := remoteFS(t, "sftp://a")
	for i := range 8 {
		name := filepath.Join(dir, "f"+string(rune('a'+i)))
		put(t, name, []byte("x"))
		pairs = append(pairs, Pair{name, testutil.RemotePath(name + ".out")})
	}
	var current, peak atomic.Int32
	src := hookFS{vfs.NewLocal(), func(offset int64) error {
		if offset != 0 {
			return nil
		}
		n := current.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		current.Add(-1)
		return nil
	}}
	q := newQueue(t, Config{Parallelism: 5, PerHost: 2})
	r := wait(t, q, q.Add(Job{Src: src, Dst: remote, Items: pairs, Options: defaults()}))
	if r.Done != 8 || peak.Load() != 2 {
		t.Fatalf("peak %d, %+v", peak.Load(), r)
	}
}

func TestRetryFailedJob(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "late")
	to := filepath.Join(dir, "out")
	q := newQueue(t, Config{})
	id := q.Add(Job{Src: vfs.NewLocal(), Dst: vfs.NewLocal(), Items: []Pair{{from, to}}, Options: defaults()})
	if r := wait(t, q, id); r.Failed != 1 {
		t.Fatalf("summary %+v", r)
	}
	put(t, from, []byte("here"))
	again, ok := q.Retry(id)
	if !ok {
		t.Fatal("nothing to retry")
	}
	if r := wait(t, q, again); r.Done != 1 {
		t.Fatalf("summary %+v", r)
	}
	if _, ok := q.Retry(again); ok {
		t.Fatal("retried a successful job")
	}
	expect(t, to, []byte("here"))
}

func TestSafeName(t *testing.T) {
	local, remote := vfs.NewLocal(), vfs.NewSFTP(nil, "sftp://x")
	tests := []struct {
		name          string
		remote, local bool // local applies to Windows
	}{
		{"file.txt", true, true},
		{"-rf", true, true},
		{"..", false, false},
		{"a/b", false, false},
		{"", false, false},
		{`..\x`, true, false},
		{"a:stream", true, false},
		{"NUL", true, false},
		{"trailing.", true, false},
		{"trailing ", true, false},
	}
	for _, tt := range tests {
		if got := SafeName(remote, tt.name); got != tt.remote {
			t.Errorf("remote %q = %v", tt.name, got)
		}
		if got := SafeName(local, tt.name); windowsLocal && got != tt.local {
			t.Errorf("local %q = %v", tt.name, got)
		}
	}
}
