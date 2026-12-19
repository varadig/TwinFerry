package tui

import (
	"context"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
)

func policyOf(i int) config.ConflictPolicy { return config.ConflictPolicy(conflictChoices[i].policy) }

// prompter answers the connection's questions with dialogs.
type prompter struct{ u *UI }

func (p prompter) HostKey(ctx context.Context, info conn.HostKeyInfo) (conn.Decision, error) {
	return ask(ctx, p.u, func(reply func(conn.Decision, error)) *dialog {
		answer := func(d conn.Decision) func() { return func() { reply(d, nil) } }
		return &dialog{title: "Unknown host", width: 64,
			items: []widget{text(printable(info.Host), "", "This server has not been seen before.",
				"Its "+printable(info.KeyType)+" key fingerprint is:", info.Fingerprint)},
			def: 2,
			buttons: []dialogButton{
				{label: "Accept ~o~nce", action: answer(conn.AcceptOnce)},
				{label: "Accept & ~s~ave", action: answer(conn.AcceptSave)},
				{label: "~C~ancel", action: answer(conn.Reject)},
			},
		}
	})
}

func (p prompter) secret(ctx context.Context, title, question string, masked bool) (string, error) {
	return ask(ctx, p.u, func(reply func(string, error)) *dialog {
		in := input("", "")
		in.masked = masked
		return &dialog{title: title, width: 56,
			items: []widget{text(wrap(question, textColumns)...), in},
			buttons: []dialogButton{
				{label: "~O~K", action: func() { reply(in.String(), nil) }},
				{label: "~C~ancel", action: func() { reply("", errCancelled) }},
			},
		}
	})
}

func (p prompter) Password(ctx context.Context, prompt string) (string, error) {
	return p.secret(ctx, "Password", prompt+":", true)
}

func (p prompter) Passphrase(ctx context.Context, keyPath string) (string, error) {
	return p.secret(ctx, "Passphrase", "Passphrase for "+keyPath+":", true)
}

func (p prompter) KeyboardInteractive(ctx context.Context, name, instruction string, questions []string, echo []bool) ([]string, error) {
	title := printable(name)
	if title == "" {
		title = "Login"
	}
	answers := make([]string, len(questions))
	for i, q := range questions {
		if i == 0 && instruction != "" {
			q = instruction + "\n" + q
		}
		a, err := p.secret(ctx, fitName(title, 30, '…'), q, !echo[i])
		if err != nil {
			return nil, err
		}
		answers[i] = a
	}
	return answers, nil
}
