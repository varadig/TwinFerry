package conn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/varadig/TwinFerry/internal/config"
)

// Prompter asks the user. Returning an error means no answer is available.
type Prompter interface {
	HostKey(ctx context.Context, info HostKeyInfo) (Decision, error)
	Password(ctx context.Context, prompt string) (string, error)
	Passphrase(ctx context.Context, keyPath string) (string, error)
	KeyboardInteractive(ctx context.Context, name, instruction string, questions []string, echo []bool) ([]string, error)
}

// SecretGetter reads stored passwords and passphrases.
type SecretGetter interface {
	Get(siteID string) (string, error)
}

const passwordTries = 3

var defaultAuth = []config.AuthMethod{config.AuthAgent, config.AuthKey, config.AuthPassword, config.AuthKeyboardInteractive}

type authChain struct {
	ctx     context.Context
	opts    *Options
	closers []io.Closer
	// cause explains a failed login better than the generic SSH error.
	cause []error
}

func (a *authChain) close() {
	for _, c := range a.closers {
		_ = c.Close()
	}
}

func (a *authChain) methods() []ssh.AuthMethod {
	order := a.opts.Auth
	if len(order) == 0 {
		order = defaultAuth
	}
	var methods []ssh.AuthMethod
	publicKeyAdded := false
	for _, m := range order {
		switch m {
		case config.AuthAgent, config.AuthKey:
			// The SSH library tries each method name once, so all keys go into one.
			if !publicKeyAdded {
				methods = append(methods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
					return a.signers(order), nil
				}))
				publicKeyAdded = true
			}
		case config.AuthPassword:
			methods = append(methods, a.password())
		case config.AuthKeyboardInteractive:
			methods = append(methods, ssh.KeyboardInteractive(a.interactive))
		}
	}
	return methods
}

func (a *authChain) signers(order []config.AuthMethod) []ssh.Signer {
	var signers []ssh.Signer
	for _, m := range order {
		switch m {
		case config.AuthAgent:
			for _, rw := range a.opts.dialAgents(a.ctx) {
				a.closers = append(a.closers, rw)
				found, err := agent.NewClient(rw).Signers()
				if err != nil {
					a.opts.Log.Debug("ssh agent unusable", "error", err)
					continue
				}
				signers = append(signers, found...)
			}
		case config.AuthKey:
			signers = append(signers, a.keyFiles()...)
		}
	}
	return signers
}

func (a *authChain) keyFiles() []ssh.Signer {
	home, _ := os.UserHomeDir()
	var paths []string
	explicit := a.opts.KeyPath != ""
	switch {
	case explicit:
		p := a.opts.KeyPath
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(home, rest)
		}
		paths = []string{p}
	case home != "":
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			paths = append(paths, filepath.Join(home, ".ssh", name))
		}
	}
	var signers []ssh.Signer
	for _, p := range paths {
		signer, err := a.keyFile(p)
		switch {
		case err == nil:
			signers = append(signers, signer)
		case explicit || !errors.Is(err, fs.ErrNotExist):
			a.opts.Log.Warn("private key unusable", "path", p, "error", err)
			a.cause = append(a.cause, fmt.Errorf("private key %s: %w", p, err))
		}
	}
	return signers
}

func (a *authChain) keyFile(path string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	signer, err := ssh.ParsePrivateKey(data)
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return signer, err
	}
	if secret, ok := a.stored(); ok {
		if signer, err := parseEncrypted(data, secret); err == nil {
			return signer, nil
		}
	}
	if a.opts.Prompter == nil {
		return nil, errors.New("passphrase required")
	}
	phrase, err := a.opts.Prompter.Passphrase(a.ctx, path)
	if err != nil {
		return nil, fmt.Errorf("passphrase: %w", err)
	}
	return parseEncrypted(data, phrase)
}

func parseEncrypted(data []byte, passphrase string) (ssh.Signer, error) {
	b := []byte(passphrase)
	defer clear(b)
	return ssh.ParsePrivateKeyWithPassphrase(data, b)
}

func (a *authChain) stored() (string, bool) {
	if a.opts.Secrets == nil || a.opts.SiteID == "" {
		return "", false
	}
	s, err := a.opts.Secrets.Get(a.opts.SiteID)
	if err != nil {
		if !errors.Is(err, config.ErrNoSecret) {
			a.opts.Log.Warn("stored secret unavailable", "site", a.opts.SiteID, "error", err)
		}
		return "", false
	}
	return s, true
}

func (a *authChain) password() ssh.AuthMethod {
	storedTried := false
	return ssh.RetryableAuthMethod(ssh.PasswordCallback(func() (string, error) {
		if !storedTried {
			storedTried = true
			if s, ok := a.stored(); ok {
				return s, nil
			}
		}
		if a.opts.Prompter == nil {
			err := errors.New("password required")
			a.cause = append(a.cause, err)
			return "", err
		}
		s, err := a.opts.Prompter.Password(a.ctx, fmt.Sprintf("Password for %s@%s", a.opts.User, a.opts.Host))
		if err != nil {
			a.cause = append(a.cause, fmt.Errorf("password: %w", err))
		}
		return s, err
	}), passwordTries)
}

func (a *authChain) interactive(name, instruction string, questions []string, echo []bool) ([]string, error) {
	// Servers may send rounds without questions that need no answer.
	if len(questions) == 0 {
		return nil, nil
	}
	if a.opts.Prompter == nil {
		return nil, errors.New("keyboard-interactive input required")
	}
	answers, err := a.opts.Prompter.KeyboardInteractive(a.ctx, name, instruction, questions, echo)
	if err != nil {
		a.cause = append(a.cause, fmt.Errorf("keyboard-interactive: %w", err))
	}
	return answers, err
}
