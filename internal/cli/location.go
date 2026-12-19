package cli

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/varadig/TwinFerry/internal/config"
	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/vfs"
)

// location is a parsed <loc>; site is nil for local paths.
type location struct {
	site *config.Site
	path string
}

func parseLocation(s string, sites []config.Site) (location, error) {
	if s == "" {
		return location{}, fmt.Errorf("%w: empty location", errUsage)
	}
	if strings.HasPrefix(s, config.URLScheme) {
		site, p, err := config.ParseURL(s, sites)
		if err != nil {
			return location{}, fmt.Errorf("%w: %w", errUsage, err)
		}
		return location{site: &site, path: p}, nil
	}
	name, p, ok := strings.Cut(s, ":")
	// A single letter is a Windows drive.
	if !ok || len(name) < 2 || strings.ContainsAny(name, `/\`) {
		return location{path: s}, nil
	}
	var found []*config.Site
	for i := range sites {
		if sites[i].Name == name {
			found = append(found, &sites[i])
		}
	}
	switch len(found) {
	case 0:
		return location{}, fmt.Errorf("%w: unknown site %q (write ./%s for a local file)", errUsage, name, s)
	case 1:
		return location{site: found[0], path: p}, nil
	default:
		return location{}, fmt.Errorf("%w: several sites are named %q", errUsage, name)
	}
}

type session struct {
	conn *conn.Conn
	fs   vfs.FS
}

func (a *app) close() {
	for _, s := range a.sessions {
		_ = s.fs.Close()
		_ = s.conn.Close()
	}
}

// open returns the file system of a location and its absolute path there.
func (a *app) open(ctx context.Context, arg string) (vfs.FS, string, error) {
	loc, err := parseLocation(arg, a.sites)
	if err != nil {
		return nil, "", err
	}
	if loc.site == nil {
		p, err := filepath.Abs(loc.path)
		if err != nil {
			return nil, "", fmt.Errorf("resolve %s: %w", loc.path, err)
		}
		return vfs.NewLocal(), p, nil
	}

	site := *loc.site
	c := conn.New(conn.Options{
		Host: site.Host, Port: site.Port, User: site.User,
		Auth: site.Auth, KeyPath: site.KeyPath, SiteID: site.ID,
		HostKeys: a.hostKeys, Prompter: a.prompter, Secrets: a.store.Secrets(), Log: a.log,
	})
	s := a.sessions[c.ID()]
	if s == nil {
		s = &session{conn: c, fs: vfs.NewSFTP(c, c.ID())}
		a.sessions[c.ID()] = s
	}

	// Relative paths start in the site's initial directory, itself relative to home.
	p := loc.path
	if !path.IsAbs(p) {
		p = path.Join(site.InitialDir, p)
	}
	if !path.IsAbs(p) {
		home, err := s.fs.Home(ctx)
		if err != nil {
			return nil, "", err
		}
		if home == "" {
			return nil, "", errors.New("server returned no home directory")
		}
		p = path.Join(home, p)
	}
	return s.fs, path.Clean(p), nil
}
