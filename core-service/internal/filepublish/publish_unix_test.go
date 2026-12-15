//go:build linux || darwin

package filepublish

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Filesystems that reject the no-replace flag (#146) still publish, and still
// refuse to replace an existing destination, with and without hard links.
func TestExclusivePublicationWithoutNativeFlag(t *testing.T) {
	restoreRename, restoreLink := exclusiveRename, linkAt
	t.Cleanup(func() { exclusiveRename, linkAt = restoreRename, restoreLink })
	exclusiveRename = func(*os.File, string, string) error { return unix.EINVAL }
	for _, hardLinks := range []bool{true, false} {
		linkAt = restoreLink
		if !hardLinks {
			linkAt = func(int, string, string) error { return unix.EPERM }
		}
		t.Run(map[bool]string{true: "hardlinks", false: "nohardlinks"}[hardLinks], TestExclusiveFileAndDirectoryPublication)
	}
}
