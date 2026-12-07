package app

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/power"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Keep the computer awake (#135). download.preventSleep chooses:
//
//	"off"    the operating system's own sleep settings apply (default)
//	"jobs"   no sleep while downloads, backfills, imports, archiving, backups
//	         or other background jobs run, and for two minutes after
//	"always" no sleep while the server runs
//
// The server holds sleep itself, so a closed or hidden dashboard does not
// matter. The display may still turn off, and the hold ends when the server
// stops.

const (
	powerCheckEvery = 15 * time.Second
	powerAfterJobs  = 2 * time.Minute
)

type powerKeeper struct {
	mu         sync.Mutex
	hold       *power.Hold
	mode       string
	reason     string
	since      int64
	err        string
	lastBusy   time.Time
	lastBytes  int64
	bytesSeen  bool
	wake       chan struct{}
	acquire    func(string) (*power.Hold, error) // tests replace it
	checkEvery time.Duration
}

func preventSleepMode(cfg map[string]any) string {
	download, _ := cfg["download"].(map[string]any)
	switch mode, _ := download["preventSleep"].(string); mode {
	case "jobs", "always":
		return mode
	}
	return "off"
}

func validPreventSleep(v any) bool {
	s, ok := v.(string)
	return ok && (s == "off" || s == "jobs" || s == "always")
}

// wakePowerKeeper re-checks at once, after settings change.
func (a *App) wakePowerKeeper() {
	select {
	case a.power.wake <- struct{}{}:
	default:
	}
}

func (a *App) runPowerKeeper(ctx context.Context) {
	every := a.power.checkEvery
	if every <= 0 {
		every = powerCheckEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	defer a.setPowerHold(false, "", "off")
	for {
		a.checkPower(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-a.power.wake:
		}
	}
}

func (a *App) checkPower(ctx context.Context) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return
	}
	mode := preventSleepMode(cfg)
	want, reason := false, ""
	switch mode {
	case "always":
		want, reason = true, "running"
	case "jobs":
		if busy := a.backgroundWork(ctx); busy != "" {
			a.power.mu.Lock()
			a.power.lastBusy = time.Now()
			a.power.mu.Unlock()
			want, reason = true, busy
		} else {
			a.power.mu.Lock()
			recent := !a.power.lastBusy.IsZero() && time.Since(a.power.lastBusy) < powerAfterJobs
			a.power.mu.Unlock()
			if recent {
				want, reason = true, "after_jobs"
			}
		}
	}
	a.setPowerHold(want, reason, mode)
}

func (a *App) setPowerHold(want bool, reason, mode string) {
	k := &a.power
	k.mu.Lock()
	changed := k.mode != mode || (k.hold != nil) != want || want && k.reason != reason
	k.mode = mode
	if !want {
		k.err = ""
	}
	switch {
	case want && k.hold == nil:
		acquire := k.acquire
		if acquire == nil {
			acquire = power.Acquire
		}
		hold, err := acquire("Telegram Media Downloader: " + powerReasons[reason])
		if err != nil {
			if errors.Is(err, power.ErrUnsupported) {
				err = errors.New("this system has no supported way to keep the computer awake (in Docker, set it on the host)")
			}
			changed = changed || k.err != err.Error()
			k.err = err.Error()
			// Asked again on the next check: a lock may become possible.
		} else {
			k.hold, k.since, k.err = hold, time.Now().UnixMilli(), ""
			a.logf("keep awake: on (%s, %s)", powerReasons[reason], hold.Method)
		}
	case !want && k.hold != nil:
		k.hold.Release()
		k.hold, k.since = nil, 0
		a.logf("keep awake: off")
	}
	k.reason = ""
	if k.hold != nil {
		k.reason = reason
	}
	k.mu.Unlock()
	if changed && a.hub != nil {
		a.hub.Broadcast(ws.Event{Type: "power_status", Flat: true, Payload: a.powerStatus()})
	}
}

func (a *App) powerStatus() map[string]any {
	k := &a.power
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]any{"mode": k.mode, "active": k.hold != nil, "reason": powerReasons[k.reason], "reasonCode": k.reason, "since": k.since, "error": nil, "method": nil}
	if out["mode"] == "" {
		out["mode"] = "off"
	}
	if k.err != "" {
		out["error"] = k.err
	}
	if k.hold != nil {
		out["method"] = k.hold.Method
	}
	return out
}

func (a *App) handlePowerStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, a.powerStatus())
}

// powerReasons describes why the computer is kept awake, by reason code.
var powerReasons = map[string]string{
	"running":     "the server is running",
	"after_jobs":  "jobs finished moments ago",
	"downloading": "downloading",
	"job":         "a background job is running",
	"archiving":   "archiving files",
	"history":     "backfilling chat history",
	"backup":      "uploading backups",
	"queued":      "downloads are queued",
}

// backgroundWork returns the reason code of the work running now, or "".
func (a *App) backgroundWork(ctx context.Context) string {
	if a.monitor != nil {
		received := a.monitor.BytesReceived()
		a.power.mu.Lock()
		moved := a.power.bytesSeen && received != a.power.lastBytes
		a.power.lastBytes, a.power.bytesSeen = received, true
		a.power.mu.Unlock()
		if moved {
			return "downloading"
		}
	}
	if a.maintenanceActive.Load() > 0 {
		return "job"
	}
	a.archiveJobs.mu.Lock()
	archiving := a.archiveJobs.status.Running
	a.archiveJobs.mu.Unlock()
	if archiving {
		return "archiving"
	}
	var queued, history, backup bool
	err := a.db.Reader.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM tgdl_work WHERE status IN ('pending','processing') AND paused=0)
			AND NOT COALESCE((SELECT paused FROM tgdl_queue_state WHERE id=1),0),
		EXISTS(SELECT 1 FROM tgdl_history_jobs WHERE state='running'),
		EXISTS(SELECT 1 FROM backup_jobs WHERE status='uploading')`).Scan(&queued, &history, &backup)
	if err != nil {
		return ""
	}
	switch {
	case history:
		return "history"
	case backup:
		return "backup"
	case queued && a.monitor != nil && a.monitor.RequireRunning() == nil:
		return "queued"
	}
	return ""
}
