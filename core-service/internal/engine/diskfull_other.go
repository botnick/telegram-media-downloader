//go:build !windows

package engine

import (
	"errors"
	"syscall"
)

// A user quota that is used up stops writes exactly like a full volume.
func isPlatformDiskFull(err error) bool {
	return errors.Is(err, syscall.EDQUOT)
}
