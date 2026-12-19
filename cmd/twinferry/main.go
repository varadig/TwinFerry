// Command twinferry is the dual-pane SFTP file manager.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/logging"
	"github.com/varadig/TwinFerry/internal/tui"
	"github.com/varadig/TwinFerry/internal/ui"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// The window runs on this goroutine, which the toolkit requires.
	err := run(ctx, os.Args[1:], os.Stderr, ui.Run)
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "twinferry:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer, show func(context.Context, ui.Options) error) error {
	flags := flag.NewFlagSet("twinferry", flag.ContinueOnError)
	flags.SetOutput(stderr)
	printVersion := flags.Bool("version", false, "print the version and exit")
	debug := flags.Bool("debug", false, "write debug records to the log")
	configDir := flags.String("config-dir", "", "configuration directory (default: depends on the mode)")
	portable := flags.Bool("portable", false, "keep all files next to the executable")
	selfTest := flags.Bool("selftest", false, "open the window and exit after the first frame")
	screenshot := flags.String("screenshot", "", "with --selftest, save that frame to a PNG file")
	if err := flags.Parse(args); err != nil {
		return err
	}

	if *printVersion {
		_, err := fmt.Println("twinferry", version)
		return err
	}

	dirs, err := appdirs.Resolve(appdirs.Options{Portable: *portable, ConfigDir: *configDir})
	if err != nil {
		return err
	}
	if err := dirs.Ensure(); err != nil {
		return err
	}
	log, closer, err := logging.New(dirs.LogFile(), *debug)
	if err != nil {
		return err
	}
	defer func() { _ = closer.Close() }()

	store := config.New(dirs)
	settings, err := store.LoadSettings()
	if err != nil {
		log.ErrorContext(ctx, "load settings", "error", err)
		return err
	}
	sites, err := store.LoadSites()
	if err != nil {
		log.ErrorContext(ctx, "load sites", "error", err)
		return err
	}
	var known []string
	if home, err := os.UserHomeDir(); err == nil {
		known = []string{filepath.Join(home, ".ssh", "known_hosts")}
	}
	log.LogAttrs(ctx, slog.LevelInfo, "started",
		slog.String("configDir", dirs.Root), slog.Bool("portable", dirs.Portable), slog.Int("sites", len(sites)))

	err = show(ctx, ui.Options{
		TUI: tui.Options{
			Dirs: dirs, Store: store, Sites: sites, Settings: settings, Log: log,
			HostKeys: conn.NewHostKeys(dirs.KnownHostsFile(), log, known...),
		},
		SelfTest:   *selfTest,
		Screenshot: *screenshot,
	})
	if err != nil {
		// A windowed program has no console, so the log is the only trace.
		log.ErrorContext(ctx, "run", "error", err)
	}
	return err
}
