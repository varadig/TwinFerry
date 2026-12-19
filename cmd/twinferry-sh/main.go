// Command twinferry-sh is the shell version of TwinFerry.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/varadig/TwinFerry/internal/cli"
	"github.com/varadig/TwinFerry/internal/tui"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second interrupt kills the process if cleanup hangs.
	context.AfterFunc(ctx, stop)
	env := cli.Env{
		Version:  version,
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Prompter: cli.NewTerminalPrompter(os.Stdin, os.Stderr),
	}
	if cli.NewTerminalPrompter(os.Stdin, os.Stdout) != nil {
		env.Interactive = func(ctx context.Context, s cli.Session) error {
			return tui.Run(ctx, tui.Options{
				Dirs: s.Dirs, Store: s.Store, Sites: s.Sites, Settings: s.Settings, Log: s.Log, HostKeys: s.HostKeys,
			})
		}
	}
	code := cli.Run(ctx, os.Args[1:], env)
	stop()
	os.Exit(code)
}
