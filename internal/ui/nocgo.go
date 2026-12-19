//go:build !cgo

package ui

import (
	"context"
	"errors"
)

// Run needs a C compiler at build time.
func Run(context.Context, Options) error {
	return errors.New("this build has no window support (built without CGO); use twinferry-sh")
}
