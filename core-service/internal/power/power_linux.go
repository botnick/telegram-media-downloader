//go:build linux

package power

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// systemd-inhibit takes a logind "sleep" lock (the screen may still blank)
// for as long as its command runs. The command waits for this process, and
// the helper also dies with it, so a killed server never leaves a lock.
func acquire(reason string) (*Hold, error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return nil, ErrUnsupported
	}
	tail, err := exec.LookPath("tail")
	if err != nil {
		return nil, ErrUnsupported
	}
	cmd := exec.Command(path, "--what=sleep", "--who=Telegram Media Downloader", "--why="+reason, "--mode=block",
		tail, "--pid="+strconv.Itoa(os.Getpid()), "-f", "/dev/null")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	return startHelper("Linux (systemd-inhibit)", cmd)
}

// killGroup ends systemd-inhibit and its waiting command together.
func killGroup(cmd *exec.Cmd) {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
	}
}
