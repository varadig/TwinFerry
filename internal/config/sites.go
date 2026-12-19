package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// AuthMethod is one step of a site's authentication chain.
type AuthMethod string

const (
	AuthAgent               AuthMethod = "agent"
	AuthKey                 AuthMethod = "key"
	AuthPassword            AuthMethod = "password"
	AuthKeyboardInteractive AuthMethod = "keyboard-interactive"
)

const DefaultSSHPort = 22

// Site is a saved connection profile. It never holds secrets.
type Site struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Group      string       `json:"group,omitempty"`
	Host       string       `json:"host"`
	Port       int          `json:"port"`
	User       string       `json:"user"`
	Auth       []AuthMethod `json:"auth"`
	KeyPath    string       `json:"keyPath,omitempty"`
	InitialDir string       `json:"initialDir,omitempty"`

	// AddressFromPeers is the host name other servers use to reach this one.
	AddressFromPeers  string `json:"direct.addressFromPeers,omitempty"`
	AllowEphemeralKey bool   `json:"allowEphemeralKey,omitempty"`
	RememberPassword  bool   `json:"rememberPassword,omitempty"`
}

// NewSiteID returns a random identifier for a new site.
func NewSiteID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Validate reports the first problem that would make the site unusable.
func (s Site) Validate() error {
	switch {
	case s.ID == "":
		return errors.New("site has no id")
	case s.Host == "":
		return fmt.Errorf("site %q: host is empty", s.Name)
	case s.Port < 1 || s.Port > 65535:
		return fmt.Errorf("site %q: invalid port %d", s.Name, s.Port)
	}
	for _, m := range s.Auth {
		switch m {
		case AuthAgent, AuthKey, AuthPassword, AuthKeyboardInteractive:
		default:
			return fmt.Errorf("site %q: unknown auth method %q", s.Name, m)
		}
	}
	return nil
}

type sitesFile struct {
	Sites []Site `json:"sites"`
}

// LoadSites returns the saved sites; a missing file means none.
func (s *Store) LoadSites() ([]Site, error) {
	var f sitesFile
	if err := readJSON(s.dirs.SitesFile(), &f); err != nil {
		return nil, err
	}
	for i := range f.Sites {
		if f.Sites[i].Port == 0 {
			f.Sites[i].Port = DefaultSSHPort
		}
	}
	if err := validateSites(f.Sites); err != nil {
		return nil, fmt.Errorf("load %s: %w", s.dirs.SitesFile(), err)
	}
	return f.Sites, nil
}

// SaveSites replaces the saved sites.
func (s *Store) SaveSites(sites []Site) error {
	if err := validateSites(sites); err != nil {
		return fmt.Errorf("save sites: %w", err)
	}
	if err := s.dirs.Ensure(); err != nil {
		return err
	}
	return writeJSON(s.dirs.SitesFile(), sitesFile{Sites: sites})
}

func validateSites(sites []Site) error {
	seen := make(map[string]bool, len(sites))
	for _, s := range sites {
		if err := s.Validate(); err != nil {
			return err
		}
		if seen[s.ID] {
			return fmt.Errorf("duplicate site id %q", s.ID)
		}
		seen[s.ID] = true
	}
	return nil
}
