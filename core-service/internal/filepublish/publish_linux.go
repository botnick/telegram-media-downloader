//go:build linux

package filepublish

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Both names are leaf names under an already opened directory.
func nativeExclusiveAt(dir *os.File, from, to string) error {
	return unix.Renameat2(int(dir.Fd()), from, int(dir.Fd()), to, unix.RENAME_NOREPLACE)
}

// Older kernels and some filesystems (older ZFS, FUSE, network and NAS mounts)
// reject the RENAME_NOREPLACE flag itself rather than the rename.
func flagUnsupported(err error) bool {
	return errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) ||
		errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP)
}
