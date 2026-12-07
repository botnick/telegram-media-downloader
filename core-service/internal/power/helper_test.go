//go:build linux

package power

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHelperHoldsUntilReleased(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	hold, err := startHelper("test", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("helper not running: %v", err)
	}
	start := time.Now()
	hold.Release()
	hold.Release()
	if cmd.ProcessState == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("helper still running after release: %v", cmd.ProcessState)
	}
}

func TestHelperThatExitsReportsItsOutput(t *testing.T) {
	_, err := startHelper("test", exec.Command("sh", "-c", "echo 'Failed to inhibit: Access denied' >&2; exit 1"))
	if err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("err=%v", err)
	}
}

// TGDL_POWER_LIVE=1 takes a real logind lock (needs a logind session).
func TestAcquireLive(t *testing.T) {
	if os.Getenv("TGDL_POWER_LIVE") == "" {
		t.Skip("set TGDL_POWER_LIVE=1")
	}
	hold, err := Acquire("live test")
	if err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("systemd-inhibit", "--list", "--no-pager").CombinedOutput()
	if !strings.Contains(string(out), "Telegram Media Downloader") {
		t.Fatalf("lock not listed:\n%s", out)
	}
	hold.Release()
	time.Sleep(200 * time.Millisecond)
	out, _ = exec.Command("systemd-inhibit", "--list", "--no-pager").CombinedOutput()
	if strings.Contains(string(out), "Telegram Media Downloader") {
		t.Fatalf("lock left after release:\n%s", out)
	}
}
