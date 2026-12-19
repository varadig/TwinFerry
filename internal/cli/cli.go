// Package cli implements the scriptable subcommands of twinferry-sh.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/varadig/TwinFerry/internal/appdirs"
	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/logging"
)

// Exit codes of twinferry-sh.
const (
	ExitOK      = 0
	ExitError   = 1
	ExitUsage   = 2
	ExitAuth    = 3
	ExitHostKey = 4
	ExitPartial = 5
)

const usage = `Usage: twinferry-sh [global options] [<command> [options] <arguments>]

Without a command the two panel interface opens.

Commands:
  ls <loc>                    list a directory
  cp [-r] [--on-conflict skip|overwrite|newer|resume] <src>... <dst>
                              copy files; without the option an existing
                              file is asked about, or kept with an error

A <loc> is a local path, site:/path or sftp://user@host[:port]/path.

Global options:
`

var errUsage = errors.New("usage error")

// Env is what the commands need from the process.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	// Prompter is nil when there is no terminal to ask on.
	Prompter conn.Prompter
	// Version is printed by --version.
	Version string
	// Interactive shows the full screen interface; nil without a terminal.
	Interactive func(context.Context, Session) error
}

// Session is what the full screen interface gets from the command line.
type Session struct {
	Dirs     appdirs.Dirs
	Store    *config.Store
	Sites    []config.Site
	Settings config.Settings
	Log      *slog.Logger
	HostKeys *conn.HostKeys
}

type app struct {
	env      Env
	dirs     appdirs.Dirs
	log      *slog.Logger
	store    *config.Store
	sites    []config.Site
	settings config.Settings
	hostKeys *conn.HostKeys
	prompter conn.Prompter
	sessions map[string]*session
}

// exitError carries the exit code of failures that were already printed.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit code %d", e.code) }

// Run executes one command line and returns the exit code.
func Run(ctx context.Context, args []string, env Env) int {
	err := run(ctx, args, env)
	var reported exitError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return ExitOK
	case errors.As(err, &reported):
		return reported.code
	}
	say(env.Stderr, "twinferry-sh: %s\n", errorText(err))
	return exitCode(err)
}

func exitCode(err error) int {
	switch {
	case errors.Is(err, errUsage):
		return ExitUsage
	case errors.Is(err, conn.ErrHostKeyChanged), errors.Is(err, conn.ErrHostKeyUnknown):
		return ExitHostKey
	case errors.Is(err, conn.ErrAuthFailed):
		return ExitAuth
	default:
		return ExitError
	}
}

// say writes a message; there is nowhere to report a failure to do so.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func newFlags(name string, out io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(out)
	return f
}

func parse(f *flag.FlagSet, args []string) error {
	err := f.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	// The flag package has printed the problem and the usage.
	return exitError{ExitUsage}
}

func run(ctx context.Context, args []string, env Env) error {
	flags := newFlags("twinferry-sh", env.Stderr)
	version := flags.Bool("version", false, "print the version and exit")
	debug := flags.Bool("debug", false, "write debug records to the log")
	configDir := flags.String("config-dir", "", "configuration directory")
	portable := flags.Bool("portable", false, "keep all files next to the executable")
	acceptNew := flags.Bool("accept-new-hostkey", false, "trust and save keys of hosts seen for the first time")
	flags.Usage = func() {
		say(env.Stderr, "%s", usage)
		flags.PrintDefaults()
	}
	if err := parse(flags, args); err != nil {
		return err
	}
	if *version {
		say(env.Stdout, "twinferry-sh %s\n", env.Version)
		return nil
	}
	rest := flags.Args()
	var command func(*app, context.Context, []string) error
	name := ""
	if len(rest) > 0 {
		name, rest = rest[0], rest[1:]
	} else if env.Interactive == nil {
		flags.Usage()
		return exitError{ExitUsage}
	}
	switch name {
	case "":
		command = (*app).interactive
	case "ls":
		command = (*app).ls
	case "cp":
		command = (*app).cp
	default:
		return fmt.Errorf("%w: unknown command %q", errUsage, name)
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

	a := &app{env: env, dirs: dirs, log: log, store: config.New(dirs), prompter: env.Prompter, sessions: map[string]*session{}}
	defer a.close()
	if a.sites, err = a.store.LoadSites(); err != nil {
		return err
	}
	if a.settings, err = a.store.LoadSettings(); err != nil {
		return err
	}
	var extra []string
	if home, err := os.UserHomeDir(); err == nil {
		extra = []string{filepath.Join(home, ".ssh", "known_hosts")}
	}
	a.hostKeys = conn.NewHostKeys(dirs.KnownHostsFile(), log, extra...)
	if *acceptNew {
		a.prompter = acceptingPrompter{env.Prompter}
	}

	err = command(a, ctx, rest)
	var reported exitError
	if err != nil && !errors.Is(err, flag.ErrHelp) && !errors.As(err, &reported) {
		log.Error("command failed", "command", name, "error", err)
	}
	return err
}

func (a *app) interactive(ctx context.Context, _ []string) error {
	return a.env.Interactive(ctx, Session{
		Dirs: a.dirs, Store: a.store, Sites: a.sites, Settings: a.settings, Log: a.log, HostKeys: a.hostKeys,
	})
}
