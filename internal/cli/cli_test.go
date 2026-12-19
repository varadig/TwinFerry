package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/testutil"
)

func TestCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	keyring.MockInit()

	srv := testutil.Start(t)
	remote := t.TempDir()
	work := t.TempDir()
	configDir := t.TempDir()

	site := func(id, name string) config.Site {
		return config.Site{
			ID: id, Name: name, Host: srv.Host, Port: srv.Port, User: testutil.User,
			Auth: []config.AuthMethod{config.AuthPassword}, InitialDir: testutil.RemotePath(remote),
		}
	}
	store := config.New(appdirs.Dirs{Root: configDir})
	if err := store.SaveSites([]config.Site{site("1", "box"), site("2", "nosecret")}); err != nil {
		t.Fatal(err)
	}
	// Both sites point at one host, so only the one used in a run logs in.
	if err := store.Secrets().Set("1", testutil.Password); err != nil {
		t.Fatal(err)
	}

	local := filepath.Join(work, "local.txt")
	if err := os.WriteFile(local, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), append([]string{"--config-dir", configDir}, args...),
			Env{Stdout: &stdout, Stderr: &stderr})
		return code, stdout.String(), stderr.String()
	}
	check := func(wantCode int, args ...string) string {
		t.Helper()
		code, out, errOut := run(args...)
		if code != wantCode {
			t.Fatalf("%q: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, out, errOut)
		}
		if code != ExitOK && errOut == "" {
			t.Fatalf("%q: silent failure", args)
		}
		if strings.Contains(out+errOut, testutil.Password) {
			t.Fatalf("%q: password printed", args)
		}
		return out
	}

	check(ExitUsage)
	check(ExitUsage, "frobnicate")
	check(ExitUsage, "ls")
	check(ExitUsage, "ls", "--nope", ".")
	check(ExitUsage, "ls", "nosuchsite:/")
	check(ExitUsage, "ls", "sftp://user:secret@host/")
	check(ExitUsage, "cp", local)
	check(ExitOK, "cp", "-h")

	if out := check(ExitOK, "ls", work); !strings.Contains(out, "local.txt") {
		t.Fatalf("ls = %q", out)
	}
	check(ExitHostKey, "ls", "box:")
	if out := check(ExitOK, "--accept-new-hostkey", "ls", "box:"); out != "" {
		t.Fatalf("ls empty = %q", out)
	}

	check(ExitOK, "cp", local, "box:")
	if out := check(ExitOK, "ls", "box:"); !strings.Contains(out, "local.txt") {
		t.Fatalf("ls = %q", out)
	}
	check(ExitError, "cp", local, "box:")
	tree := filepath.Join(work, "tree")
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check(ExitOK, "cp", "-r", tree, "box:")
	// A directory that was already there is not a partial success.
	check(ExitError, "cp", "-r", tree, "box:")
	check(ExitOK, "cp", "--on-conflict", "skip", local, "box:")
	check(ExitOK, "cp", "--on-conflict", "overwrite", local, "box:")
	check(ExitUsage, "cp", "--on-conflict", "maybe", local, "box:")
	check(ExitOK, "cp", "box:local.txt", "box:copy.txt")
	url := "sftp://" + testutil.User + "@" + net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port)) +
		testutil.RemotePath(remote) + "/copy.txt"
	down := filepath.Join(work, "down.txt")
	check(ExitOK, "cp", url, down)
	if data, err := os.ReadFile(down); err != nil || string(data) != "data" {
		t.Fatalf("download = %q %v", data, err)
	}
	check(ExitPartial, "cp", local, filepath.Join(work, "missing"), t.TempDir())
	check(ExitError, "cp", local, down, filepath.Join(work, "not-a-dir"))

	check(ExitAuth, "ls", "nosecret:")
	check(ExitAuth, "cp", "nosecret:x", work)

	other, _ := testutil.NewSigner(t)
	addr := knownhosts.Normalize(net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port)))
	known := filepath.Join(configDir, "known_hosts")
	if err := os.WriteFile(known, []byte(knownhosts.Line([]string{addr}, other.PublicKey())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(ExitHostKey, "--accept-new-hostkey", "ls", "box:")

	log, err := os.ReadFile(appdirs.Dirs{Root: configDir}.LogFile())
	if err != nil || bytes.Contains(log, []byte(testutil.Password)) {
		t.Fatalf("log: %v", err)
	}
}

func TestParseLocation(t *testing.T) {
	sites := []config.Site{
		{Name: "web", Host: "web.example", Port: 22, User: "me"},
		{Name: "dup", Host: "a"},
		{Name: "dup", Host: "b"},
	}
	tests := []struct {
		in      string
		host    string // empty means local
		port    int
		path    string
		wantErr bool
	}{
		{in: "file.txt", path: "file.txt"},
		{in: `C:\temp\x`, path: `C:\temp\x`},
		{in: "./a:b", path: "./a:b"},
		{in: "web:/var/www", host: "web.example", port: 22, path: "/var/www"},
		{in: "web:", host: "web.example", port: 22},
		{in: "sftp://bob@h:2222/a b#?%20", host: "h", port: 2222, path: "/a b#?%20"},
		{in: "sftp://bob@[::1]:2200/x", host: "::1", port: 2200, path: "/x"},
		{in: "sftp://bob@[::1]", host: "::1", port: 22},
		{in: "sftp://me@web.example", host: "web.example", port: 22},
		{in: "sftp://bob:pw@h/x", wantErr: true},
		{in: "sftp://h:0/x", wantErr: true},
		{in: "sftp:///x", wantErr: true},
		{in: "dup:/", wantErr: true},
		{in: "unknown:/", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		loc, err := parseLocation(tt.in, sites)
		if (err != nil) != tt.wantErr || (err != nil && !errors.Is(err, errUsage)) {
			t.Errorf("%q: err = %v", tt.in, err)
			continue
		}
		if tt.wantErr {
			continue
		}
		var host string
		var port int
		if loc.site != nil {
			host, port = loc.site.Host, loc.site.Port
		}
		if host != tt.host || port != tt.port || loc.path != tt.path {
			t.Errorf("%q = %s %d %q", tt.in, host, port, loc.path)
		}
	}
}

func TestPrintable(t *testing.T) {
	tests := map[string]string{
		"plain árvíztűrő": "plain árvíztűrő",
		"a\x1b[31mb":      `a\x1b[31mb`,
		"two\nlines":      `two\nlines`,
	}
	for in, want := range tests {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q", in, got)
		}
	}
}
