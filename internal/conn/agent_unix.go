//go:build !windows

package conn

import (
	"context"
	"io"
	"net"
	"os"
)

func systemAgents(ctx context.Context) []io.ReadWriteCloser {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil
	}
	return []io.ReadWriteCloser{c}
}
