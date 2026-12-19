package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/transfer"
)

var (
	errNoTerminal  = errors.New("cannot ask: no terminal")
	errNotReplaced = errors.New("not replaced")
)

type terminal struct {
	in  *os.File
	out io.Writer
}

// NewTerminalPrompter returns nil unless both streams are terminals, so that
// scripts fail instead of waiting for input.
func NewTerminalPrompter(in, out *os.File) conn.Prompter {
	if !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return nil
	}
	return &terminal{in: in, out: out}
}

func (t *terminal) read(ctx context.Context, prompt string, echo bool) (string, error) {
	fd := int(t.in.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", fmt.Errorf("read terminal: %w", err)
	}
	say(t.out, "%s", prompt)
	type answer struct {
		s   string
		err error
	}
	ch := make(chan answer, 1)
	go func() {
		if echo {
			s, err := bufio.NewReader(t.in).ReadString('\n')
			ch <- answer{strings.TrimRight(s, "\r\n"), err}
			return
		}
		b, err := term.ReadPassword(fd)
		say(t.out, "\n")
		ch <- answer{string(b), err}
		clear(b)
	}()
	select {
	case a := <-ch:
		return a.s, a.err
	case <-ctx.Done():
		// The pending read left echo switched off.
		_ = term.Restore(fd, state)
		say(t.out, "\n")
		return "", ctx.Err()
	}
}

func (t *terminal) HostKey(ctx context.Context, info conn.HostKeyInfo) (conn.Decision, error) {
	say(t.out, "Unknown host %s\n%s key fingerprint: %s\n", printable(info.Host), printable(info.KeyType), info.Fingerprint)
	s, err := t.read(ctx, "[a]ccept once, accept and [s]ave, or [c]ancel? [c] ", true)
	if err != nil {
		return conn.Reject, err
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "a":
		return conn.AcceptOnce, nil
	case "s":
		return conn.AcceptSave, nil
	default:
		return conn.Reject, nil
	}
}

func (t *terminal) Password(ctx context.Context, prompt string) (string, error) {
	return t.read(ctx, printable(prompt)+": ", false)
}

func (t *terminal) Passphrase(ctx context.Context, keyPath string) (string, error) {
	return t.read(ctx, "Passphrase for "+printable(keyPath)+": ", false)
}

func (t *terminal) KeyboardInteractive(ctx context.Context, name, instruction string, questions []string, echo []bool) ([]string, error) {
	for _, s := range []string{name, instruction} {
		if s != "" {
			say(t.out, "%s\n", printable(s))
		}
	}
	answers := make([]string, len(questions))
	for i, q := range questions {
		a, err := t.read(ctx, printable(q), echo[i])
		if err != nil {
			return nil, err
		}
		answers[i] = a
	}
	return answers, nil
}

// conflictAsker is implemented by prompters that can ask about existing files.
type conflictAsker interface {
	Conflict(context.Context, transfer.Conflict) (transfer.Resolution, error)
}

var conflictAnswers = map[string]config.ConflictPolicy{
	"o": config.ConflictOverwrite,
	"s": config.ConflictSkip,
	"r": config.ConflictRename,
	"n": config.ConflictOverwriteIfNewer,
}

// Conflict treats a capital answer as applying to all remaining files.
func (t *terminal) Conflict(ctx context.Context, c transfer.Conflict) (transfer.Resolution, error) {
	say(t.out, "%s exists (%d bytes, %s); source has %d bytes, %s\n", printable(c.To),
		c.Existing.Size, c.Existing.ModTime.Format(dateFormat), c.Source.Size, c.Source.ModTime.Format(dateFormat))
	s, err := t.read(ctx, "[o]verwrite, [s]kip, [r]ename, if [n]ewer (capital: all), [c]ancel? [c] ", true)
	if err != nil {
		return transfer.Resolution{}, err
	}
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	policy, ok := conflictAnswers[lower]
	if !ok {
		return transfer.Resolution{}, errNotReplaced
	}
	return transfer.Resolution{Policy: policy, ApplyToAll: s != lower}, nil
}

// acceptingPrompter implements --accept-new-hostkey; changed keys never reach it.
type acceptingPrompter struct{ next conn.Prompter }

func (acceptingPrompter) HostKey(context.Context, conn.HostKeyInfo) (conn.Decision, error) {
	return conn.AcceptSave, nil
}

func (p acceptingPrompter) Password(ctx context.Context, prompt string) (string, error) {
	if p.next == nil {
		return "", errNoTerminal
	}
	return p.next.Password(ctx, prompt)
}

func (p acceptingPrompter) Passphrase(ctx context.Context, keyPath string) (string, error) {
	if p.next == nil {
		return "", errNoTerminal
	}
	return p.next.Passphrase(ctx, keyPath)
}

func (p acceptingPrompter) KeyboardInteractive(ctx context.Context, name, instruction string, questions []string, echo []bool) ([]string, error) {
	if p.next == nil {
		return nil, errNoTerminal
	}
	return p.next.KeyboardInteractive(ctx, name, instruction, questions, echo)
}
