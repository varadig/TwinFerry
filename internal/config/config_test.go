package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/varadig/TwinFerry/internal/appdirs"
)

func newStore(t *testing.T, root string) (*Store, appdirs.Dirs) {
	t.Helper()
	dirs := appdirs.Dirs{Root: root}
	if err := dirs.Ensure(); err != nil {
		t.Fatal(err)
	}
	return New(dirs), dirs
}

func validSite() Site {
	return Site{ID: "a", Name: "web01", Host: "web01.example", Port: 22, User: "u", Auth: []AuthMethod{AuthAgent}}
}

func TestSitesRoundTrip(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested")
	d := New(appdirs.Dirs{Root: root})
	dirs := appdirs.Dirs{Root: root}
	if got, err := d.LoadSites(); err != nil || len(got) != 0 {
		t.Fatalf("empty load = %v, %v", got, err)
	}
	site := validSite()
	site.AddressFromPeers = "10.0.0.2"
	for _, want := range [][]Site{{site}, {validSite()}} {
		if err := d.SaveSites(want); err != nil {
			t.Fatal(err)
		}
		got, err := d.LoadSites()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 { // sites.json and logs/
		t.Fatalf("leftover files: %v", entries)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dirs.SitesFile())
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %v", perm)
		}
	}
}

func TestSaveSitesRejectsInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Site)
	}{
		{"no id", func(s *Site) { s.ID = "" }},
		{"no host", func(s *Site) { s.Host = "" }},
		{"port zero", func(s *Site) { s.Port = 0 }},
		{"port too big", func(s *Site) { s.Port = 70000 }},
		{"auth", func(s *Site) { s.Auth = []AuthMethod{"telepathy"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validSite()
			tt.mutate(&s)
			store, _ := newStore(t, t.TempDir())
			if err := store.SaveSites([]Site{s}); err == nil {
				t.Fatal("want error")
			}
		})
	}
	store, _ := newStore(t, t.TempDir())
	if err := store.SaveSites([]Site{validSite(), validSite()}); err == nil {
		t.Fatal("want duplicate id error")
	}
}

func TestLoadSites(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantPort int
		wantErr  bool
	}{
		{"default port", `{"sites":[{"id":"a","host":"h"}]}`, 22, false},
		{"bom", "\ufeff" + `{"sites":[{"id":"a","host":"h","port":2222}]}`, 2222, false},
		{"corrupt", `{"sites":[`, 0, true},
		{"invalid site", `{"sites":[{"id":"a"}]}`, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, dirs := newStore(t, t.TempDir())
			if err := os.WriteFile(dirs.SitesFile(), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := d.LoadSites()
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !tt.wantErr && got[0].Port != tt.wantPort {
				t.Fatalf("port = %d", got[0].Port)
			}
		})
	}
}

func TestLoadSettings(t *testing.T) {
	partial := DefaultSettings()
	partial.Transfer.Parallelism = 8
	partial.Transfer.PreserveMTime = false

	tests := []struct {
		name    string
		content string
		want    Settings
		wantErr bool
	}{
		{"missing", "", DefaultSettings(), false},
		{"partial keeps defaults", `{"transfer":{"parallelism":8,"preserveMTime":false}}`, partial, false},
		{"out of range", `{"transfer":{"parallelism":-1,"perHostLimit":0,"conflict":"x","symlinks":""}}`, DefaultSettings(), false},
		{"corrupt", `{`, DefaultSettings(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, dirs := newStore(t, t.TempDir())
			if tt.content != "" {
				if err := os.WriteFile(dirs.SettingsFile(), []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := d.LoadSettings()
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	d, _ := newStore(t, t.TempDir())
	want := DefaultSettings()
	want.UI.Left.ColumnWidths = map[string]float32{"name": 200}
	want.UI.Right.SortDescending = true
	if err := d.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	got, err := d.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestSecrets(t *testing.T) {
	keyring.MockInit()
	secrets := New(appdirs.Dirs{}).Secrets()
	if _, err := secrets.Get("a"); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("err = %v", err)
	}
	if err := secrets.Set("a", "hunter2"); err != nil {
		t.Fatal(err)
	}
	if got, err := secrets.Get("a"); err != nil || got != "hunter2" {
		t.Fatalf("got %q, %v", got, err)
	}
	for range 2 {
		if err := secrets.Delete("a"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPortableSecretsNeverReachKeychain(t *testing.T) {
	keyring.MockInit()
	if err := keyring.Set(keyringService, secretKey("a"), "installed"); err != nil {
		t.Fatal(err)
	}
	secrets := New(appdirs.Dirs{Portable: true}).Secrets()
	if err := secrets.Set("b", "hunter2"); !errors.Is(err, ErrSecretsDisabled) {
		t.Fatalf("set = %v", err)
	}
	if _, err := keyring.Get(keyringService, secretKey("b")); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("keychain written: %v", err)
	}
	if _, err := secrets.Get("a"); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("get = %v", err)
	}
	if err := secrets.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Get(keyringService, secretKey("a")); err != nil {
		t.Fatalf("installed secret removed: %v", err)
	}
}

func TestNewSiteID(t *testing.T) {
	a, b := NewSiteID(), NewSiteID()
	if len(a) != 32 || a == b {
		t.Fatalf("ids %q %q", a, b)
	}
}
