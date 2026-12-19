package config

import (
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const keyringService = "TwinFerry"

var (
	// ErrNoSecret means nothing is stored for the site.
	ErrNoSecret = errors.New("no stored secret")
	// ErrSecretsDisabled means the current mode cannot store secrets.
	ErrSecretsDisabled = errors.New("secrets cannot be stored in portable mode")
)

// SecretStore keeps site passwords and passphrases.
type SecretStore interface {
	Set(siteID, secret string) error
	Get(siteID string) (string, error)
	Delete(siteID string) error
}

// Secrets returns the OS keychain in installed mode. Portable mode must not
// touch the keychain, so it stores nothing.
func (s *Store) Secrets() SecretStore {
	if s.dirs.Portable {
		return noSecrets{}
	}
	return keychain{}
}

type noSecrets struct{}

func (noSecrets) Set(string, string) error   { return ErrSecretsDisabled }
func (noSecrets) Get(string) (string, error) { return "", ErrNoSecret }
func (noSecrets) Delete(string) error        { return nil }

type keychain struct{}

func secretKey(siteID string) string { return "site:" + siteID }

func (keychain) Set(siteID, secret string) error {
	if err := keyring.Set(keyringService, secretKey(siteID), secret); err != nil {
		return fmt.Errorf("store secret for site %s: %w", siteID, err)
	}
	return nil
}

func (keychain) Get(siteID string) (string, error) {
	s, err := keyring.Get(keyringService, secretKey(siteID))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoSecret
	}
	if err != nil {
		return "", fmt.Errorf("read secret for site %s: %w", siteID, err)
	}
	return s, nil
}

func (keychain) Delete(siteID string) error {
	err := keyring.Delete(keyringService, secretKey(siteID))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("delete secret for site %s: %w", siteID, err)
	}
	return nil
}
