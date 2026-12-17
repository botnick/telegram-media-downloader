//go:build windows

package engine

import (
	"errors"
	"syscall"
)

// Windows reports a full volume as ERROR_DISK_FULL (112) or
// ERROR_HANDLE_DISK_FULL (39), never as syscall.ENOSPC.
func isPlatformDiskFull(err error) bool {
	return errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))
}
