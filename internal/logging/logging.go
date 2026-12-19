// Package logging sets up the JSON log file.
package logging

import (
	"io"
	"log/slog"
	"strings"
)

const (
	maxFileSize = 5 << 20
	fileCount   = 5
)

const redacted = "[REDACTED]"

var secretKeys = []string{"password", "passphrase", "secret", "privatekey", "private_key"}

// New returns a JSON logger writing to path and the closer of that file.
// With debug set, debug records are included.
func New(path string, debug bool) (*slog.Logger, io.Closer, error) {
	f, err := openRotating(path, maxFileSize, fileCount)
	if err != nil {
		return nil, nil, err
	}
	return newLogger(f, debug), f, nil
}

func newLogger(w io.Writer, debug bool) *slog.Logger {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: redact}))
}

// redact is a safety net for attributes named like secrets; callers must still
// not pass secrets to the logger.
func redact(_ []string, a slog.Attr) slog.Attr {
	key := strings.ToLower(a.Key)
	for _, s := range secretKeys {
		if strings.Contains(key, s) {
			return slog.String(a.Key, redacted)
		}
	}
	return a
}
