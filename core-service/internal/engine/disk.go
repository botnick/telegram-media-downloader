package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Disk-space guard (#147). When the volume that holds the downloads runs
// low, workers stop claiming new downloads (jobs stay pending) until free
// space is back above the threshold plus a small hysteresis. A download
// that fails because the disk is full does not spend one of its attempts:
// it goes back to the queue and pauses claiming the same way. This pause is
// separate from the operator's queue pause flag.

const (
	DiskReasonLow  = "low_disk"  // free space under download.minFreeGB
	DiskReasonFull = "disk_full" // a download hit ENOSPC / ERROR_DISK_FULL
)

// diskCheckInterval bounds how often free space is measured. Workers ask
// before every claim, and idle workers poll every second, so this is also
// the periodic re-check that resumes the queue on its own.
var diskCheckInterval = 5 * time.Second

// diskFullHold is the minimum pause after a disk-full error even if the
// measured space looks fine again (the failed partial file was just freed).
var diskFullHold = 30 * time.Second

// DiskStatus is the dashboard view of the guard. It never carries the path.
type DiskStatus struct {
	Enabled      bool   `json:"enabled"`
	Paused       bool   `json:"paused"`
	Reason       string `json:"reason,omitempty"`
	FreeBytes    uint64 `json:"freeBytes"`
	MinFreeBytes uint64 `json:"minFreeBytes"`
	ResumeBytes  uint64 `json:"resumeBytes"`
	Override     bool   `json:"override"`
	CheckedAt    int64  `json:"checkedAt"`
	Error        string `json:"error,omitempty"`
}

type diskGuard struct {
	mu        sync.Mutex
	path      string
	minFree   uint64
	free      func(string) (uint64, error)
	listener  func(DiskStatus)
	now       func() time.Time
	paused    bool
	reason    string
	need      uint64 // after a disk-full error: free bytes required to resume
	fullUntil time.Time
	override  bool
	freeBytes uint64
	measured  bool
	checkedAt time.Time
	lastErr   string
}

func (g *diskGuard) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// hysteresis is the extra room needed before a paused queue resumes:
// a tenth of the threshold, between 64 MiB and 1 GiB.
func hysteresis(threshold uint64) uint64 {
	return min(max(threshold/10, 64<<20), 1<<30)
}

func (g *diskGuard) resumeAtLocked() uint64 {
	base := max(g.minFree, g.need)
	if base == 0 {
		return 0
	}
	return base + hysteresis(base)
}

func (g *diskGuard) statusLocked() DiskStatus {
	return DiskStatus{
		Enabled:      g.minFree > 0 && g.free != nil && g.path != "",
		Paused:       g.paused,
		Reason:       g.reason,
		FreeBytes:    g.freeBytes,
		MinFreeBytes: g.minFree,
		ResumeBytes:  g.resumeAtLocked(),
		Override:     g.override,
		CheckedAt:    unixMilliOrZero(g.checkedAt),
		Error:        g.lastErr,
	}
}

func unixMilliOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// measureLocked reads the free space of the downloads volume. A downloads
// folder that does not exist yet is measured on its nearest existing parent.
func (g *diskGuard) measureLocked() {
	g.checkedAt = g.clock()
	if g.free == nil || g.path == "" {
		return
	}
	path := filepath.Clean(g.path)
	for {
		if _, err := os.Stat(path); err == nil {
			break
		}
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
	}
	free, err := g.free(path)
	if err != nil {
		g.lastErr = err.Error()
		return
	}
	g.lastErr = ""
	g.freeBytes = free
	g.measured = true
}

// evaluateLocked applies the thresholds to the last measurement and reports
// whether the paused state or reason changed.
func (g *diskGuard) evaluateLocked() bool {
	wasPaused, wasReason := g.paused, g.reason
	now := g.clock()
	resumeAt := g.resumeAtLocked()
	// Unknown free space never pauses for low disk; a disk-full pause then
	// lasts its hold time.
	roomy := !g.measured || g.freeBytes >= resumeAt
	if g.paused {
		switch {
		case g.override:
			g.paused, g.reason, g.need = false, "", 0
		case g.reason == DiskReasonFull && now.Before(g.fullUntil):
			// Hold at least diskFullHold after a disk-full error.
		case roomy:
			g.paused, g.reason, g.need = false, "", 0
		}
	}
	if g.override && g.measured && g.freeBytes >= resumeAt {
		// Space is back: a later drop pauses again.
		g.override = false
	}
	if !g.paused && !g.override && g.measured && g.minFree > 0 && g.free != nil && g.freeBytes < g.minFree {
		g.paused, g.reason = true, DiskReasonLow
	}
	return wasPaused != g.paused || wasReason != g.reason
}

func (g *diskGuard) notify(st DiskStatus) {
	g.mu.Lock()
	listener := g.listener
	g.mu.Unlock()
	if listener != nil {
		listener(st)
	}
}

// allow reports whether workers may claim new downloads, re-measuring the
// disk at most every diskCheckInterval.
func (g *diskGuard) allow() bool {
	g.mu.Lock()
	if g.free == nil && !g.paused {
		g.mu.Unlock()
		return true
	}
	changed := false
	if g.checkedAt.IsZero() || g.clock().Sub(g.checkedAt) >= diskCheckInterval {
		g.measureLocked()
		changed = g.evaluateLocked()
	} else if g.paused && g.reason == DiskReasonFull && !g.clock().Before(g.fullUntil) {
		changed = g.evaluateLocked()
	}
	ok := !g.paused
	st := g.statusLocked()
	g.mu.Unlock()
	if changed {
		g.notify(st)
	}
	return ok
}

// markFull pauses claiming after a disk-full error. need is the size of the
// job that failed; the queue resumes once that much (or the configured
// threshold, whichever is larger) plus the hysteresis is free again.
func (g *diskGuard) markFull(need int64) {
	g.mu.Lock()
	changed := !g.paused || g.reason != DiskReasonFull
	g.paused, g.reason, g.override = true, DiskReasonFull, false
	g.need = max(g.need, uint64(max(need, 0)))
	g.fullUntil = g.clock().Add(diskFullHold)
	g.measureLocked()
	st := g.statusLocked()
	g.mu.Unlock()
	if changed {
		g.notify(st)
	}
}

// recheck measures now. force resumes even below the threshold ("Resume
// anyway"); the override lasts until free space recovers or a download
// hits a disk-full error.
func (g *diskGuard) recheck(force bool) DiskStatus {
	g.mu.Lock()
	if force && g.paused {
		g.override = true
	}
	if !force && g.reason == DiskReasonFull {
		// "Check again" ends the disk-full hold early; space must still be
		// back above the resume level.
		g.fullUntil = time.Time{}
	}
	g.measureLocked()
	changed := g.evaluateLocked()
	st := g.statusLocked()
	g.mu.Unlock()
	if changed {
		g.notify(st)
	}
	return st
}

func (g *diskGuard) configure(path string, minFree uint64, free func(string) (uint64, error)) {
	g.mu.Lock()
	g.path, g.minFree = path, minFree
	if free != nil {
		g.free = free
	}
	g.measureLocked()
	changed := g.evaluateLocked()
	st := g.statusLocked()
	g.mu.Unlock()
	if changed {
		g.notify(st)
	}
}

func (g *diskGuard) status() DiskStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statusLocked()
}

// SetDiskGuard sets the downloads folder, the minimum free bytes (0 turns
// the threshold off; disk-full errors still pause) and the free-space
// function. A nil free keeps the previous function. Applies immediately.
func (c *Controller) SetDiskGuard(path string, minFreeBytes uint64, free func(string) (uint64, error)) {
	c.disk.configure(path, minFreeBytes, free)
	c.wakeRun()
}

// SetDiskListener is called (outside locks) whenever the guard pauses or
// resumes claiming.
func (c *Controller) SetDiskListener(listener func(DiskStatus)) {
	c.disk.mu.Lock()
	c.disk.listener = listener
	c.disk.mu.Unlock()
}

// DiskStatus returns the guard's last known state without measuring.
func (c *Controller) DiskStatus() DiskStatus { return c.disk.status() }

// RecheckDisk measures free space now and resumes the queue if there is
// room; force resumes even when there is not.
func (c *Controller) RecheckDisk(force bool) DiskStatus {
	st := c.disk.recheck(force)
	c.wakeRun()
	return st
}

func (c *Controller) wakeRun() {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run != nil && run.wake != nil {
		c.wake(run)
	}
}

// IsDiskFull reports whether err means the volume ran out of space.
func IsDiskFull(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) || isPlatformDiskFull(err) {
		return true
	}
	// Some layers flatten the error into text.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no space left on device") ||
		strings.Contains(msg, "not enough space on the disk") ||
		strings.Contains(msg, "disk quota exceeded")
}
