//go:build linux || darwin

package filepublish

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Seams for tests that simulate filesystems without the native flag or
// without hard links.
var (
	exclusiveRename = nativeExclusiveAt
	linkAt          = func(fd int, from, to string) error { return unix.Linkat(fd, from, fd, to, 0) }
)

func renameExclusiveAt(dir *os.File, from, to string) error {
	err := exclusiveRename(dir, from, to)
	if err == nil || !flagUnsupported(err) {
		return err
	}
	return fallbackExclusiveAt(int(dir.Fd()), from, to)
}

// fallbackExclusiveAt publishes without the no-replace rename flag. A regular
// file is hard-linked to the destination, which fails atomically when the
// destination exists, and the source name is then removed. Directories and
// filesystems without hard links check that the destination is absent and use
// a plain rename; only a destination created in between those two steps can
// be replaced.
func fallbackExclusiveAt(fd int, from, to string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(fd, from, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		err := linkAt(fd, from, to)
		if err == nil {
			// The file is published. A leftover source name is removed by the
			// caller's cleanup of its temporary file.
			_ = unix.Unlinkat(fd, from, 0)
			return nil
		}
		if errors.Is(err, unix.EEXIST) {
			return err
		}
	}
	if err := unix.Fstatat(fd, to, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return unix.EEXIST
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	return unix.Renameat(fd, from, fd, to)
}
