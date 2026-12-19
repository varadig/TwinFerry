package logging

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactAndLevel(t *testing.T) {
	tests := []struct {
		name      string
		debug     bool
		wantDebug bool
	}{
		{"info only", false, false},
		{"debug", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := newLogger(&buf, tt.debug)
			log.Debug("dbg")
			log.Info("login", "Password", "hunter2", slog.Group("auth", "passphrase", "hunter3"), "site", "web01")
			out := buf.String()
			if strings.Contains(out, "hunter") {
				t.Fatalf("secret leaked: %s", out)
			}
			if !strings.Contains(out, `"site":"web01"`) {
				t.Fatalf("attribute lost: %s", out)
			}
			if got := strings.Contains(out, `"msg":"dbg"`); got != tt.wantDebug {
				t.Fatalf("debug record present = %v", got)
			}
		})
	}
}

func TestRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	r, err := openRotating(path, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"aaaaaaaa", "bbbbbbbb", "cccccccc", "dddddddd"} {
		if _, err := r.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{path: "dddddddd", path + ".1": "cccccccc", path + ".2": "bbbbbbbb"} {
		got, err := os.ReadFile(name)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf("too many backups: %v", err)
	}
	if _, err := r.Write([]byte("e")); err == nil {
		t.Fatal("write after close succeeded")
	}
}

func TestNewAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	for _, msg := range []string{"first", "second"} {
		log, c, err := New(path, false)
		if err != nil {
			t.Fatal(err)
		}
		log.Info(msg)
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "first") || !strings.Contains(string(got), "second") {
		t.Fatalf("log = %s", got)
	}
}
