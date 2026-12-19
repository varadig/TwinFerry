package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/transfer"
	"github.com/varadig/TwinFerry/internal/vfs"
)

const dateFormat = "2006-01-02 15:04"

// printable keeps names and messages sent by a server from controlling the terminal.
func printable(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return s
	}
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}

func (a *app) ls(ctx context.Context, args []string) error {
	flags := newFlags("ls", a.env.Stderr)
	if err := parse(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("%w: ls needs exactly one location", errUsage)
	}
	fsys, p, err := a.open(ctx, flags.Arg(0))
	if err != nil {
		return err
	}
	e, err := fsys.Stat(ctx, p)
	if err != nil {
		return err
	}
	entries := []vfs.Entry{e}
	if e.IsDir {
		if entries, err = fsys.List(ctx, p); err != nil {
			return err
		}
	}
	slices.SortFunc(entries, func(x, y vfs.Entry) int {
		if x.IsDir != y.IsDir {
			if x.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(x.Name, y.Name)
	})
	for _, e := range entries {
		name := printable(e.Name)
		if e.IsDir {
			name += "/"
		}
		if e.IsLink {
			name += " -> " + printable(e.LinkTarget)
		}
		if _, err := fmt.Fprintf(a.env.Stdout, "%s %12d %s %s\n",
			e.Mode, e.Size, e.ModTime.Format(dateFormat), name); err != nil {
			return err
		}
	}
	return nil
}

var conflictFlags = map[string]config.ConflictPolicy{
	"":          config.ConflictAsk,
	"skip":      config.ConflictSkip,
	"overwrite": config.ConflictOverwrite,
	"newer":     config.ConflictOverwriteIfNewer,
	"resume":    config.ConflictResume,
}

func (a *app) cp(ctx context.Context, args []string) error {
	flags := newFlags("cp", a.env.Stderr)
	recursive := flags.Bool("r", false, "copy directories recursively")
	onConflict := flags.String("on-conflict", "", "skip|overwrite|newer|resume (default: ask on a terminal, else fail)")
	if err := parse(flags, args); err != nil {
		return err
	}
	policy, ok := conflictFlags[*onConflict]
	if !ok {
		return fmt.Errorf("%w: unknown conflict policy %q", errUsage, *onConflict)
	}
	if flags.NArg() < 2 {
		return fmt.Errorf("%w: cp needs a source and a destination", errUsage)
	}
	sources, target := flags.Args()[:flags.NArg()-1], flags.Arg(flags.NArg()-1)
	dst, dstPath, err := a.open(ctx, target)
	if err != nil {
		return err
	}
	info, statErr := dst.Stat(ctx, dstPath)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	intoDir := statErr == nil && info.IsDir
	wantsDir := len(sources) > 1 || strings.HasSuffix(target, "/") || strings.HasSuffix(target, `\`)
	if wantsDir && !intoDir {
		return fmt.Errorf("destination %s is not a directory", target)
	}

	var succeeded, failed, code int
	failure := func(p string, err error) {
		failed++
		if code == 0 {
			code = exitCode(err)
		}
		say(a.env.Stderr, "twinferry-sh: %s: %s\n", printable(p), errorText(err))
	}
	t := a.settings.Transfer
	// One job per source file system, so that "apply to all" spans the sources.
	var jobs []*transfer.Job
	byFS := map[string]*transfer.Job{}
	for _, arg := range sources {
		src, srcPath, err := a.open(ctx, arg)
		if err != nil {
			failure(arg, err)
			continue
		}
		to := dstPath
		if intoDir {
			name := transfer.Base(src, srcPath)
			if !transfer.SafeName(dst, name) {
				failure(arg, transfer.ErrUnsafe)
				continue
			}
			to = dst.Join(dstPath, name)
		}
		j := byFS[src.ID()]
		if j == nil {
			j = &transfer.Job{Src: src, Dst: dst, Options: transfer.Options{
				Recursive:           *recursive,
				Conflict:            policy,
				Symlinks:            t.Symlinks,
				PreserveMTime:       t.PreserveMTime,
				PreservePermissions: t.PreservePermissions,
			}}
			byFS[src.ID()] = j
			jobs = append(jobs, j)
		}
		j.Items = append(j.Items, transfer.Pair{From: srcPath, To: to})
	}

	cfg := transfer.Config{
		Parallelism: t.Parallelism, PerHost: t.PerHostLimit, MemoryCapMiB: t.RelayMemoryCapMiB, Log: a.log,
	}
	if asker, ok := a.env.Prompter.(conflictAsker); ok {
		cfg.Resolve = asker.Conflict
	}
	queue := transfer.NewQueue(ctx, cfg)
	defer queue.Close()
	for _, j := range jobs {
		// Canceling ctx cancels the job, which still has to clean up.
		summary, err := queue.Wait(context.WithoutCancel(ctx), queue.Add(*j))
		if err != nil {
			return err
		}
		succeeded += summary.Done + summary.Skipped
		for _, f := range summary.Failures {
			failure(f.From, f.Err)
		}
		if summary.Cancelled > 0 {
			failure(target, fmt.Errorf("%d items not copied: %w", summary.Cancelled, context.Canceled))
		}
	}
	switch {
	case failed == 0:
		return nil
	case succeeded > 0:
		return exitError{ExitPartial}
	default:
		return exitError{code}
	}
}

// errorText puts the parts of a joined error on one line.
func errorText(err error) string {
	return printable(strings.ReplaceAll(err.Error(), "\n", ": "))
}
