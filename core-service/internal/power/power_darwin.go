//go:build darwin

package power

import (
	"os"
	"os/exec"
	"strconv"
)

// caffeinate -i holds idle sleep without keeping the display on; -w ends it
// together with this process even if the server is killed.
func acquire(string) (*Hold, error) {
	path, err := exec.LookPath("caffeinate")
	if err != nil {
		return nil, ErrUnsupported
	}
	return startHelper("macOS (caffeinate)", exec.Command(path, "-i", "-w", strconv.Itoa(os.Getpid())))
}

func killGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
