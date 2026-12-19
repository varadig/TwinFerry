package conn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/testutil"
)

type fakePrompter struct {
	decision   Decision
	password   string
	passphrase string
	asked      int
}

func (f *fakePrompter) HostKey(context.Context, HostKeyInfo) (Decision, error) {
	f.asked++
	return f.decision, nil
}

func (f *fakePrompter) Password(context.Context, string) (string, error) { return f.password, nil }

func (f *fakePrompter) Passphrase(context.Context, string) (string, error) { return f.passphrase, nil }

func (f *fakePrompter) KeyboardInteractive(context.Context, string, string, []string, []bool) ([]string, error) {
	return nil, errors.New("not supported")
}

type mapSecrets map[string]string

func (m mapSecrets) Get(id string) (string, error) {
	if s, ok := m[id]; ok {
		return s, nil
	}
	return "", config.ErrNoSecret
}

func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func options(s *testutil.Server, hostKeys *HostKeys, p Prompter) Options {
	return Options{
		Host: s.Host, Port: s.Port, User: testutil.User,
		Auth: []config.AuthMethod{config.AuthPassword}, HostKeys: hostKeys, Prompter: p,
	}
}

func newHostKeys(t *testing.T) (*HostKeys, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	return NewHostKeys(path, slog.New(slog.DiscardHandler)), path
}

func connect(t *testing.T, o Options) error {
	t.Helper()
	c := New(o)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := c.SSH(ctx)
	return err
}

func TestHostKeyDecisions(t *testing.T) {
	srv := testutil.Start(t)
	tests := []struct {
		name        string
		decision    Decision
		wantErr     error
		wantSaved   bool
		wantPrompts int // over two connections sharing the verifier
	}{
		{"reject", Reject, ErrHostKeyUnknown, false, 2},
		{"once", AcceptOnce, nil, false, 1},
		{"save", AcceptSave, nil, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			hostKeys, path := newHostKeys(t)
			p := &fakePrompter{decision: tt.decision, password: testutil.Password}
			for range 2 {
				if err := connect(t, options(srv, hostKeys, p)); !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			}
			if p.asked != tt.wantPrompts {
				t.Fatalf("prompted %d times", p.asked)
			}
			_, err := os.Stat(path)
			if (err == nil) != tt.wantSaved {
				t.Fatalf("saved = %v", err == nil)
			}
		})
	}
}

func TestChangedHostKeyIsNeverAccepted(t *testing.T) {
	srv := testutil.Start(t)
	addr := knownhosts.Normalize(net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port)))
	other, _ := testutil.NewSigner(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ssh.NewPublicKey(&ec.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, known := range map[string]ssh.PublicKey{"same type": other.PublicKey(), "other type": ecKey} {
		for _, file := range []string{"own", "extra"} {
			t.Run(name+" in "+file, func(t *testing.T) {
				isolateHome(t)
				dir := t.TempDir()
				own, extra := filepath.Join(dir, "own"), filepath.Join(dir, "extra")
				line := knownhosts.Line([]string{addr}, known) + "\n"
				if err := os.WriteFile(filepath.Join(dir, file), []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				p := &fakePrompter{decision: AcceptSave, password: testutil.Password}
				err := connect(t, options(srv, NewHostKeys(own, slog.New(slog.DiscardHandler), extra), p))
				if !errors.Is(err, ErrHostKeyChanged) {
					t.Fatalf("err = %v", err)
				}
				if p.asked != 0 {
					t.Fatal("changed key was offered for acceptance")
				}
			})
		}
	}
}

func TestSavedKeyAfterLineWithoutNewline(t *testing.T) {
	isolateHome(t)
	srv := testutil.Start(t)
	other, _ := testutil.NewSigner(t)
	hostKeys, path := newHostKeys(t)
	line := knownhosts.Line([]string{"elsewhere"}, other.PublicKey())
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &fakePrompter{decision: AcceptSave, password: testutil.Password}
	if err := connect(t, options(srv, hostKeys, p)); err != nil {
		t.Fatal(err)
	}
	if err := connect(t, options(srv, NewHostKeys(path, hostKeys.log), nil)); err == nil {
		t.Fatal("password login without prompter succeeded")
	} else if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("saved key not accepted: %v", err)
	}
}

func TestAuthentication(t *testing.T) {
	srv := testutil.Start(t)
	signer, private := testutil.NewSigner(t)
	srv.AuthorizedKey = signer.PublicKey()

	dir := t.TempDir()
	writeKey := func(name string, block *pem.Block, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	plain := writeKey("plain", block, err)
	block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("open sesame"))
	encrypted := writeKey("encrypted", block, err)

	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: private}); err != nil {
		t.Fatal(err)
	}
	fromKeyring := func(context.Context) []io.ReadWriteCloser {
		client, server := net.Pipe()
		go func() { _ = agent.ServeAgent(keyring, server) }()
		return []io.ReadWriteCloser{client}
	}
	noAgent := func(context.Context) []io.ReadWriteCloser { return nil }

	type auth = []config.AuthMethod
	tests := []struct {
		name    string
		mutate  func(*Options)
		wantErr error
	}{
		{"password prompt", func(o *Options) { o.Prompter = &fakePrompter{password: testutil.Password} }, nil},
		{"stored password", func(o *Options) { o.SiteID, o.Secrets = "a", mapSecrets{"a": testutil.Password} }, nil},
		{"wrong stored then prompt", func(o *Options) {
			o.SiteID, o.Secrets = "a", mapSecrets{"a": "old"}
			o.Prompter = &fakePrompter{password: testutil.Password}
		}, nil},
		{"wrong password", func(o *Options) { o.Prompter = &fakePrompter{password: "nope"} }, ErrAuthFailed},
		{"no prompter", func(*Options) {}, ErrAuthFailed},
		{"key file", func(o *Options) { o.Auth, o.KeyPath = auth{config.AuthKey}, plain }, nil},
		{"encrypted key prompt", func(o *Options) {
			o.Auth, o.KeyPath = auth{config.AuthKey}, encrypted
			o.Prompter = &fakePrompter{passphrase: "open sesame"}
		}, nil},
		{"encrypted key stored", func(o *Options) {
			o.Auth, o.KeyPath = auth{config.AuthKey}, encrypted
			o.SiteID, o.Secrets = "a", mapSecrets{"a": "open sesame"}
		}, nil},
		{"missing key file", func(o *Options) { o.Auth, o.KeyPath = auth{config.AuthKey}, plain+".none" }, ErrAuthFailed},
		{"agent", func(o *Options) { o.Auth, o.Agents = auth{config.AuthAgent}, fromKeyring }, nil},
		{"empty agent then key file", func(o *Options) {
			o.Auth, o.Agents, o.KeyPath = auth{config.AuthAgent, config.AuthKey}, noAgent, plain
		}, nil},
		{"key fails then password", func(o *Options) {
			o.Auth, o.KeyPath = auth{config.AuthKey, config.AuthPassword}, plain+".none"
			o.Prompter = &fakePrompter{password: testutil.Password}
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			hostKeys, path := newHostKeys(t)
			addr := net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
			line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, srv.HostKey) + "\n"
			if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			o := options(srv, hostKeys, nil)
			tt.mutate(&o)
			if err := connect(t, o); !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestReconnectAndKeepalive(t *testing.T) {
	isolateHome(t)
	srv := testutil.Start(t)
	hostKeys, _ := newHostKeys(t)
	o := options(srv, hostKeys, &fakePrompter{decision: AcceptOnce, password: testutil.Password})
	o.Keepalive = 20 * time.Millisecond
	c := New(o)
	defer func() { _ = c.Close() }()
	ctx := context.Background()

	first, err := c.SSH(ctx)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if again, err := c.SSH(ctx); err != nil || again != first {
		t.Fatalf("healthy connection replaced: %v", err)
	}

	waitDead := func() {
		t.Helper()
		done := make(chan struct{})
		go func() { _ = first.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("connection still alive")
		}
	}
	srv.Mute.Store(true)
	waitDead()
	srv.Mute.Store(false)

	deadline := time.Now().Add(5 * time.Second)
	for {
		next, err := c.SSH(ctx)
		if err == nil && next != first {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not reconnected: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := srv.Logins.Load(); n != 2 {
		t.Fatalf("logins = %d", n)
	}
}

func TestDialFailures(t *testing.T) {
	isolateHome(t)
	hostKeys, _ := newHostKeys(t)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	defer func() { _ = l.Close() }()

	// The listener accepts but never speaks, so only the context can end it.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	c := New(Options{Host: "127.0.0.1", Port: port, User: "u", HostKeys: hostKeys})
	if _, err := c.SSH(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	_ = l.Close()
	if _, err := c.SSH(context.Background()); !errors.Is(err, ErrNotReachable) {
		t.Fatalf("err = %v", err)
	}
	_ = c.Close()
	if _, err := c.SSH(context.Background()); !errors.Is(err, errClosed) {
		t.Fatalf("err = %v", err)
	}
}

func TestReplaceChangedKey(t *testing.T) {
	srv := testutil.Start(t)
	addr := net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port))
	host := knownhosts.Normalize(addr)
	old, _ := testutil.NewSigner(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ssh.NewPublicKey(&ec.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	line := func(name string, key ssh.PublicKey) string { return knownhosts.Line([]string{name}, key) + "\n" }
	other := line("elsewhere", old.PublicKey())

	tests := []struct {
		name, own, extra string
	}{
		{"own file", "# comment\n" + other + line(host, old.PublicKey()), ""},
		{"hashed", line(knownhosts.HashHostname(host), old.PublicKey()) + other, ""},
		{"shared line", line("elsewhere,"+host, old.PublicKey()), ""},
		{"wildcard", line("[127.0.0.?]:"+strconv.Itoa(srv.Port), old.PublicKey()) + other, ""},
		{"OpenSSH file only", "", line(host, old.PublicKey())},
		{"other key type in OpenSSH file", "", line(host, ecKey)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateHome(t)
			dir := t.TempDir()
			own, extra := filepath.Join(dir, "own"), filepath.Join(dir, "extra")
			for path, content := range map[string]string{own: tt.own, extra: tt.extra} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			keys := NewHostKeys(own, slog.New(slog.DiscardHandler), extra)
			o := options(srv, keys, &fakePrompter{password: testutil.Password})
			var changed *HostKeyError
			if err := connect(t, o); !errors.As(err, &changed) || !changed.Changed || changed.Offered == nil {
				t.Fatalf("err = %v", err)
			}
			if err := keys.Replace(changed.Host, changed.Offered); err != nil {
				t.Fatal(err)
			}
			if err := connect(t, o); err != nil {
				t.Fatalf("still refused: %v", err)
			}
			got, err := os.ReadFile(own)
			if err != nil {
				t.Fatal(err)
			}
			for _, keep := range []string{"# comment", "elsewhere"} {
				if strings.Contains(tt.own, keep) && !strings.Contains(string(got), keep) {
					t.Fatalf("lost %q: %s", keep, got)
				}
			}
			if after, err := os.ReadFile(extra); err != nil || string(after) != tt.extra {
				t.Fatalf("OpenSSH file changed: %v", err)
			}
		})
	}
}
