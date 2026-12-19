package conn

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

var (
	ErrHostKeyChanged = errors.New("host key changed")
	ErrHostKeyUnknown = errors.New("host key unknown")
	ErrAuthFailed     = errors.New("authentication failed")
	ErrNotReachable   = errors.New("host not reachable")
)

// HostKeyError reports a host key that was not trusted.
type HostKeyError struct {
	Host        string
	Fingerprint string
	Changed     bool
	Known       []string // fingerprints on record for a changed key
	// Offered is the server's key when the user may replace the record with
	// it; nil for unknown and revoked keys.
	Offered ssh.PublicKey
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("HOST KEY CHANGED for %s (offered %s): someone may be intercepting the connection", e.Host, e.Fingerprint)
	}
	return fmt.Sprintf("unknown host key for %s (%s)", e.Host, e.Fingerprint)
}

func (e *HostKeyError) Unwrap() error {
	if e.Changed {
		return ErrHostKeyChanged
	}
	return ErrHostKeyUnknown
}
