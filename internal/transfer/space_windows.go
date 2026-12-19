package transfer

import (
	"errors"
	"syscall"
)

func diskFull(err error) bool {
	const handleDiskFull, diskFullCode = syscall.Errno(39), syscall.Errno(112)
	return errors.Is(err, handleDiskFull) || errors.Is(err, diskFullCode)
}
