package transfer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"

	"github.com/pkg/sftp"

	"github.com/varadig/TwinFerry/internal/conn"
)

var (
	ErrExists   = errors.New("destination already exists")
	ErrIsDir    = errors.New("is a directory (not copied without recursion)")
	ErrSpecial  = errors.New("not a regular file, directory or symlink")
	ErrUnsafe   = errors.New("name is not safe on the destination")
	ErrIntoSelf = errors.New("cannot copy a directory into itself")
	ErrSameFile = errors.New("source and destination are the same")
	ErrVerify   = errors.New("destination size differs from the data sent")
	ErrNoSpace  = errors.New("no space left on destination")

	errTooDeep = errors.New("directory tree too deep (symlink loop?)")
)

// transient reports whether trying again, on a new connection if needed, can help.
func transient(err error) bool {
	switch {
	case errors.Is(err, context.Canceled),
		errors.Is(err, fs.ErrPermission),
		errors.Is(err, fs.ErrNotExist),
		errors.Is(err, ErrNoSpace),
		errors.Is(err, conn.ErrAuthFailed),
		errors.Is(err, conn.ErrHostKeyChanged),
		errors.Is(err, conn.ErrHostKeyUnknown):
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) ||
		errors.Is(err, conn.ErrNotReachable) ||
		errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, context.DeadlineExceeded)
}

func classify(err error) error {
	if diskFull(err) {
		return errors.Join(ErrNoSpace, err)
	}
	return err
}
