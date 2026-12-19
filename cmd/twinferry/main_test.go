package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/varadig/TwinFerry/internal/ui"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		sites   string
		args    []string
		wantErr bool
	}{
		{name: "fresh dir"},
		{name: "debug", args: []string{"--debug"}},
		{name: "portable", args: []string{"--portable"}},
		{name: "corrupt sites", sites: "{", wantErr: true},
		{name: "unknown flag", args: []string{"--nope"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.sites != "" {
				if err := os.WriteFile(filepath.Join(dir, "sites.json"), []byte(tt.sites), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := append([]string{"--config-dir", dir}, tt.args...)
			shown := false
			show := func(_ context.Context, o ui.Options) error {
				shown = o.TUI.Store != nil && o.TUI.HostKeys != nil
				return nil
			}
			err := run(context.Background(), args, io.Discard, show)
			if (err != nil) != tt.wantErr || shown == tt.wantErr {
				t.Fatalf("err = %v, window shown = %v", err, shown)
			}
		})
	}
}
