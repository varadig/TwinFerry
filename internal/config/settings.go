package config

// ConflictPolicy decides what happens when the destination already exists.
type ConflictPolicy string

const (
	ConflictAsk                  ConflictPolicy = "ask"
	ConflictOverwrite            ConflictPolicy = "overwrite"
	ConflictSkip                 ConflictPolicy = "skip"
	ConflictOverwriteIfNewer     ConflictPolicy = "overwrite-if-newer"
	ConflictOverwriteIfSizeDiffs ConflictPolicy = "overwrite-if-size-differs"
	ConflictResume               ConflictPolicy = "resume"
	ConflictRename               ConflictPolicy = "rename"
)

// SymlinkMode decides how symlinks are copied.
type SymlinkMode string

const (
	SymlinkAsLink SymlinkMode = "link"
	SymlinkFollow SymlinkMode = "follow"
)

// Settings holds the UI and transfer defaults.
type Settings struct {
	Transfer TransferSettings `json:"transfer"`
	UI       UISettings       `json:"ui"`
}

type TransferSettings struct {
	Parallelism         int            `json:"parallelism"`
	PerHostLimit        int            `json:"perHostLimit"`
	SFTPSessionsPerHost int            `json:"sftpSessionsPerHost"`
	RelayMemoryCapMiB   int            `json:"relayMemoryCapMiB"`
	Conflict            ConflictPolicy `json:"conflict"`
	Symlinks            SymlinkMode    `json:"symlinks"`
	PreserveMTime       bool           `json:"preserveMTime"`
	PreservePermissions bool           `json:"preservePermissions"`
}

type UISettings struct {
	Theme   string `json:"theme"`
	Glyphs  string `json:"glyphs"` // "auto", "unicode" or "ascii"
	ISODate bool   `json:"isoDate"`
	// FontFile replaces the built-in font of the window with a monospace one.
	FontFile string `json:"fontFile,omitempty"`

	Left  PaneSettings `json:"left"`
	Right PaneSettings `json:"right"`
}

type PaneSettings struct {
	View           string             `json:"view"` // "brief", "full" or "detailed"
	SortColumn     string             `json:"sortColumn"`
	SortDescending bool               `json:"sortDescending"`
	ColumnWidths   map[string]float32 `json:"columnWidths,omitempty"`
}

// DefaultSettings returns the settings used when nothing is saved.
func DefaultSettings() Settings {
	return Settings{
		Transfer: TransferSettings{
			Parallelism:         3,
			PerHostLimit:        2,
			SFTPSessionsPerHost: 4,
			RelayMemoryCapMiB:   64,
			Conflict:            ConflictAsk,
			Symlinks:            SymlinkAsLink,
			PreserveMTime:       true,
			PreservePermissions: true,
		},
		UI: UISettings{
			Theme:  "dn-classic",
			Glyphs: "auto",
			Left:   PaneSettings{View: "full", SortColumn: "name"},
			Right:  PaneSettings{View: "full", SortColumn: "name"},
		},
	}
}

// LoadSettings overlays the saved file on the defaults. Values that are out of
// range fall back to their default.
func (s *Store) LoadSettings() (Settings, error) {
	v := DefaultSettings()
	if err := readJSON(s.dirs.SettingsFile(), &v); err != nil {
		return DefaultSettings(), err
	}
	v.normalize()
	return v, nil
}

// SaveSettings replaces the saved settings.
func (s *Store) SaveSettings(v Settings) error {
	if err := s.dirs.Ensure(); err != nil {
		return err
	}
	return writeJSON(s.dirs.SettingsFile(), v)
}

func (s *Settings) normalize() {
	def := DefaultSettings().Transfer
	t := &s.Transfer
	positive := func(v *int, fallback int) {
		if *v <= 0 {
			*v = fallback
		}
	}
	positive(&t.Parallelism, def.Parallelism)
	positive(&t.PerHostLimit, def.PerHostLimit)
	positive(&t.SFTPSessionsPerHost, def.SFTPSessionsPerHost)
	positive(&t.RelayMemoryCapMiB, def.RelayMemoryCapMiB)
	switch t.Conflict {
	case ConflictAsk, ConflictOverwrite, ConflictSkip, ConflictOverwriteIfNewer,
		ConflictOverwriteIfSizeDiffs, ConflictResume, ConflictRename:
	default:
		t.Conflict = def.Conflict
	}
	switch t.Symlinks {
	case SymlinkAsLink, SymlinkFollow:
	default:
		t.Symlinks = def.Symlinks
	}
}
