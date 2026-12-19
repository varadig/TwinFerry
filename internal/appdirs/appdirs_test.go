package appdirs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolve(t *testing.T) {
	userDir := t.TempDir()
	for _, env := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(env, userDir)
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(cfg, "TwinFerry")

	tests := []struct {
		name         string
		exe          string // relative to the case's temp dir
		marker       string // file to create, relative
		markerIsDir  bool
		portableFlag bool
		configDir    string
		wantPortable bool
		wantRoot     string // relative; "" means the installed location
	}{
		{name: "installed", exe: "bin/twinferry"},
		{name: "marker", exe: "bin/twinferry", marker: "bin/portable", wantPortable: true, wantRoot: "bin/TwinFerry-data"},
		{name: "marker is a directory", exe: "bin/twinferry", marker: "bin/portable", markerIsDir: true},
		{name: "flag", exe: "bin/twinferry", portableFlag: true, wantPortable: true, wantRoot: "bin/TwinFerry-data"},
		{name: "app bundle", exe: "x/TwinFerry.app/Contents/MacOS/twinferry", marker: "x/portable", wantPortable: true, wantRoot: "x/TwinFerry-data"},
		{name: "override", exe: "bin/twinferry", configDir: "custom", wantRoot: "custom"},
		{name: "override keeps portable", exe: "bin/twinferry", portableFlag: true, configDir: "custom", wantPortable: true, wantRoot: "custom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			abs := func(p string) string { return filepath.Join(tmp, filepath.FromSlash(p)) }
			if err := os.MkdirAll(filepath.Dir(abs(tt.exe)), 0o700); err != nil {
				t.Fatal(err)
			}
			if tt.marker != "" {
				var err error
				if tt.markerIsDir {
					err = os.Mkdir(abs(tt.marker), 0o700)
				} else {
					err = os.WriteFile(abs(tt.marker), nil, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			o := Options{Executable: abs(tt.exe), Portable: tt.portableFlag}
			if tt.configDir != "" {
				o.ConfigDir = abs(tt.configDir)
			}
			got, err := Resolve(o)
			if err != nil {
				t.Fatal(err)
			}
			want := Dirs{Root: installed, Portable: tt.wantPortable}
			if tt.wantRoot != "" {
				want.Root = abs(tt.wantRoot)
			}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestEnsure(t *testing.T) {
	d := Dirs{Root: filepath.Join(t.TempDir(), "a", "b")}
	for range 2 {
		if err := d.Ensure(); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(d.LogDir()); err != nil || !info.IsDir() {
		t.Fatalf("log dir: %v", err)
	}
}
