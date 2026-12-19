package conn

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Decision is the user's answer to an unknown host key.
type Decision int

const (
	Reject Decision = iota
	AcceptOnce
	AcceptSave
)

// HostKeyInfo is what the user needs to judge an unknown key.
type HostKeyInfo struct {
	Host        string
	KeyType     string
	Fingerprint string
}

// HostKeys verifies server keys against our known_hosts file and read-only
// extra files.
type HostKeys struct {
	own   string
	extra []string
	log   *slog.Logger

	mu   sync.Mutex
	once map[string]bool
}

func NewHostKeys(own string, log *slog.Logger, extra ...string) *HostKeys {
	return &HostKeys{own: own, extra: extra, log: log, once: map[string]bool{}}
}

func (h *HostKeys) database() (ssh.HostKeyCallback, error) {
	var own []string
	if _, err := os.Stat(h.own); err == nil {
		own = []string{h.own}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("check %s: %w", h.own, err)
	}
	all := slices.Clone(own)
	for _, f := range h.extra {
		if _, err := os.Stat(f); err == nil {
			all = append(all, f)
		}
	}
	db, err := knownhosts.New(all...)
	if err != nil && len(all) > len(own) {
		// A line we cannot parse in the user's OpenSSH file must not block every connection.
		h.log.Warn("ignoring unreadable known_hosts file", "error", err)
		db, err = knownhosts.New(own...)
	}
	if err != nil {
		return nil, fmt.Errorf("read known_hosts: %w", err)
	}
	return db, nil
}

type probeKey struct{}

func (probeKey) Type() string                        { return "probe" }
func (probeKey) Marshal() []byte                     { return []byte("probe") }
func (probeKey) Verify([]byte, *ssh.Signature) error { return errors.New("probe key") }

// recorded returns the keys a database holds for addr.
func recorded(db ssh.HostKeyCallback, addr string) []knownhosts.KnownKey {
	var keyErr *knownhosts.KeyError
	if !errors.As(db(addr, &net.TCPAddr{IP: net.IPv4zero}, probeKey{}), &keyErr) {
		return nil
	}
	return keyErr.Want
}

// algorithms restricts the handshake to the key types already on record, so
// that a server preferring another type is not mistaken for a changed key.
func (h *HostKeys) algorithms(addr string) ([]string, error) {
	db, err := h.database()
	if err != nil {
		return nil, err
	}
	known := recorded(db, addr)
	if _, err := os.Stat(h.own); err == nil {
		// A replaced key is in our file only; its type must not compete with
		// the outdated one left in the OpenSSH file.
		own, err := knownhosts.New(h.own)
		if err != nil {
			return nil, fmt.Errorf("read known_hosts: %w", err)
		}
		if mine := recorded(own, addr); len(mine) > 0 {
			known = mine
		}
	}
	var algos []string
	for _, known := range known {
		if t := known.Key.Type(); t == ssh.KeyAlgoRSA {
			algos = append(algos, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			algos = append(algos, t)
		}
	}
	return algos, nil
}

func (h *HostKeys) verify(ctx context.Context, p Prompter, addr string, remote net.Addr, key ssh.PublicKey) error {
	// Serialized so that two connections to one new host prompt only once.
	h.mu.Lock()
	defer h.mu.Unlock()

	db, err := h.database()
	if err != nil {
		return err
	}
	err = db(addr, remote, key)
	if err == nil {
		return nil
	}
	info := HostKeyInfo{Host: addr, KeyType: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)}
	var keyErr *knownhosts.KeyError
	var revoked *knownhosts.RevokedError
	switch {
	case errors.As(err, &revoked):
		return &HostKeyError{Host: addr, Fingerprint: info.Fingerprint, Changed: true}
	case !errors.As(err, &keyErr):
		return fmt.Errorf("verify host key of %s: %w", addr, err)
	}

	id := knownhosts.Normalize(addr) + " " + string(key.Marshal())
	if h.once[id] {
		return nil
	}
	if len(keyErr.Want) > 0 {
		changed := &HostKeyError{Host: addr, Fingerprint: info.Fingerprint, Changed: true, Offered: key}
		for _, k := range keyErr.Want {
			changed.Known = append(changed.Known, ssh.FingerprintSHA256(k.Key))
		}
		return changed
	}
	unknown := &HostKeyError{Host: addr, Fingerprint: info.Fingerprint}
	if p == nil {
		return unknown
	}
	decision, err := p.HostKey(ctx, info)
	if err != nil {
		return errors.Join(unknown, err)
	}
	switch decision {
	case AcceptOnce:
		h.once[id] = true
		return nil
	case AcceptSave:
		return h.save(addr, key)
	default:
		return unknown
	}
}

func (h *HostKeys) save(addr string, key ssh.PublicKey) (err error) {
	f, err := os.OpenFile(h.own, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("save host key: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("save host key: %w", cerr)
		}
	}()
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, key) + "\n"
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			line = "\n" + line
		}
	}
	if _, err := f.WriteString(line); err != nil {
		return fmt.Errorf("save host key: %w", err)
	}
	return nil
}

// Replace records key as the only key of addr in our known_hosts file. The line
// goes first, so it also wins over wildcard lines. Extra files are not changed.
func (h *HostKeys) Replace(addr string, key ssh.PublicKey) (err error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	old, err := os.ReadFile(h.own)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("replace host key: %w", err)
	}
	host := knownhosts.Normalize(addr)
	var out strings.Builder
	out.WriteString(knownhosts.Line([]string{host}, key) + "\n")
	for line := range strings.Lines(string(old)) {
		if kept, ok := withoutHost(strings.TrimRight(line, "\r\n"), host); ok {
			out.WriteString(kept + "\n")
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(h.own), "known_hosts.*.tmp")
	if err != nil {
		return fmt.Errorf("replace host key: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("replace host key: %w", err)
		}
	}()
	if _, err = tmp.WriteString(out.String()); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), h.own); err != nil {
		return err
	}
	h.log.Warn("host key replaced", "host", addr, "fingerprint", ssh.FingerprintSHA256(key))
	return nil
}

// withoutHost removes host from a known_hosts line and reports whether anything
// of the line remains. Comments and marker lines stay as they are.
func withoutHost(line, host string) (string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 || strings.HasPrefix(fields[0], "#") || strings.HasPrefix(fields[0], "@") {
		return line, true
	}
	names := strings.Split(fields[0], ",")
	rest := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == host || hashedMatch(n, host) })
	switch {
	case len(rest) == len(names):
		return line, true
	case len(rest) == 0:
		return "", false
	}
	fields[0] = strings.Join(rest, ",")
	return strings.Join(fields, " "), true
}

// hashedMatch checks an OpenSSH "|1|salt|hash" host name.
func hashedMatch(name, host string) bool {
	parts := strings.Split(name, "|")
	if len(parts) != 4 || parts[1] != "1" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	// SHA-1 is what the file format prescribes.
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(host))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)) == parts[3]
}
