package config

import (
	"errors"
	"fmt"
	"net"
	"os/user"
	"strconv"
	"strings"
)

// URLScheme starts an ad-hoc location.
const URLScheme = "sftp://"

// ParseURL reads sftp://[user@]host[:port][/path]. A saved site of the same
// account is returned instead of an ad-hoc one. It does not use net/url,
// because '#', '?' and '%' are ordinary in file names.
func ParseURL(s string, sites []Site) (Site, string, error) {
	rest, ok := strings.CutPrefix(s, URLScheme)
	if !ok {
		return Site{}, "", fmt.Errorf("not an %s address", URLScheme)
	}
	authority, p := rest, ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		authority, p = rest[:i], rest[i:]
	}
	var name string
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		name, authority = authority[:i], authority[i+1:]
		if strings.ContainsRune(name, ':') {
			return Site{}, "", errors.New("passwords are not accepted in an address")
		}
	}
	host, port := authority, DefaultSSHPort
	if h, ps, err := net.SplitHostPort(authority); err == nil {
		n, err := strconv.Atoi(ps)
		if err != nil || n < 1 || n > 65535 {
			return Site{}, "", fmt.Errorf("invalid port %q", ps)
		}
		host, port = h, n
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if host == "" {
		return Site{}, "", errors.New("host is empty")
	}
	if name == "" {
		u, err := user.Current()
		if err != nil {
			return Site{}, "", fmt.Errorf("determine user name: %w", err)
		}
		name = u.Username[strings.LastIndex(u.Username, `\`)+1:]
	}
	for _, site := range sites {
		if site.Host == host && site.Port == port && site.User == name {
			return site, p, nil
		}
	}
	return Site{Name: host, Host: host, Port: port, User: name}, p, nil
}
