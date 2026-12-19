// Package appdirs resolves where TwinFerry keeps its files in installed and portable mode.
package appdirs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	appDirName      = "TwinFerry"
	portableDirName = "TwinFerry-data"
	portableMarker  = "portable"
)

// Options selects the mode and location.
type Options struct {
	Portable   bool   // force portable mode even without the marker file
	ConfigDir  string // overrides the data directory; the mode is unaffected
	Executable string // path of the running binary; empty means os.Executable
}

// Dirs is the resolved data directory and the files inside it.
type Dirs struct {
	Root     string
	Portable bool
}

// Resolve picks portable mode when requested or when a marker file sits next to
// the executable (next to the .app bundle on macOS).
func Resolve(o Options) (Dirs, error) {
	exe := o.Executable
	if exe == "" {
		var err error
		if exe, err = executable(); err != nil {
			return Dirs{}, err
		}
	}
	base := portableBase(exe)

	portable := o.Portable
	if !portable {
		marker := filepath.Join(base, portableMarker)
		info, err := os.Stat(marker)
		switch {
		case err == nil:
			portable = info.Mode().IsRegular()
		case !errors.Is(err, fs.ErrNotExist):
			// Guessing installed mode here could write into the user profile.
			return Dirs{}, fmt.Errorf("check portable marker %s: %w", marker, err)
		}
	}

	d := Dirs{Root: o.ConfigDir, Portable: portable}
	switch {
	case d.Root != "":
	case portable:
		d.Root = filepath.Join(base, portableDirName)
	default:
		cfg, err := os.UserConfigDir()
		if err != nil {
			return Dirs{}, fmt.Errorf("locate user config dir: %w", err)
		}
		d.Root = filepath.Join(cfg, appDirName)
	}
	return d, nil
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate executable: %w", err)
	}
	// A symlink such as /usr/local/bin/twinferry-sh must resolve to the real location.
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func portableBase(exe string) string {
	dir := filepath.Dir(exe)
	contents := filepath.Dir(dir)
	bundle := filepath.Dir(contents)
	if filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app") {
		return filepath.Dir(bundle)
	}
	return dir
}

// Ensure creates the data and log directories, accessible to the current user only.
// On Windows the mode is ignored and the ACL is inherited from the parent.
func (d Dirs) Ensure() error {
	for _, dir := range []string{d.Root, d.LogDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
	}
	return nil
}

func (d Dirs) SitesFile() string      { return filepath.Join(d.Root, "sites.json") }
func (d Dirs) SettingsFile() string   { return filepath.Join(d.Root, "settings.json") }
func (d Dirs) KnownHostsFile() string { return filepath.Join(d.Root, "known_hosts") }
func (d Dirs) LogDir() string         { return filepath.Join(d.Root, "logs") }
func (d Dirs) LogFile() string        { return filepath.Join(d.LogDir(), "twinferry.log") }
