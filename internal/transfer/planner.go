// Package transfer queues transfer jobs and picks the copy strategy for each.
package transfer

import "github.com/varadig/TwinFerry/internal/vfs"

// Strategy names how the data of an item travels.
type Strategy string

const (
	StrategyLocal  Strategy = "local"  // at least one side is this machine
	StrategyRelay  Strategy = "relay"  // between servers, through RAM
	StrategyRename Strategy = "rename" // moved without copying
)

// Plan returns the strategy of a job.
func Plan(src, dst vfs.FS, move bool) Strategy {
	switch {
	case move && src.ID() == dst.ID():
		return StrategyRename
	case src.Kind() == vfs.SFTP && dst.Kind() == vfs.SFTP:
		return StrategyRelay
	default:
		return StrategyLocal
	}
}
