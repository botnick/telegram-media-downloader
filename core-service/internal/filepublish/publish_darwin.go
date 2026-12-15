//go:build darwin

package filepublish

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func nativeExclusiveAt(dir *os.File, from, to string) error {
	return unix.RenameatxNp(int(dir.Fd()), from, int(dir.Fd()), to, unix.RENAME_EXCL)
}

// Some volumes (SMB, FUSE, older formats) reject RENAME_EXCL itself.
func flagUnsupported(err error) bool {
	return errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) ||
		errors.Is(err, unix.EOPNOTSUPP)
}
