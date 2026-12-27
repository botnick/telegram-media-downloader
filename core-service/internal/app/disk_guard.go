package app

import (
	"fmt"
	"math"
	"net/http"

	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Low-disk pause of the download queue (#147). download.minFreeGB is the
// free space (GiB) the downloads volume must keep; below it the engine
// stops starting downloads, keeps them queued and resumes on its own when
// space is back. 0 turns the threshold off (a disk-full error still pauses).

const (
	defaultMinFreeGB = 1.0
	maxMinFreeGB     = 1 << 20 // 1 PiB, far beyond any real volume
)

// diskFreeBytes is replaced in tests.
var diskFreeBytes = backup.FreeBytes

func registerDiskGuardRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/queue/disk", a.requireSession(http.HandlerFunc(a.handleQueueDiskStatus)))
	mux.Handle("POST /api/queue/disk/recheck", a.requireAdmin(http.HandlerFunc(a.handleQueueDiskRecheck)))
}

// minFreeGBFromConfig reads download.minFreeGB; missing or invalid values
// use the default.
func minFreeGBFromConfig(download map[string]any) float64 {
	raw, present := download["minFreeGB"]
	if !present || raw == nil {
		return defaultMinFreeGB
	}
	n := number(raw, -1)
	if n < 0 || n > maxMinFreeGB {
		return defaultMinFreeGB
	}
	return n
}

func validateMinFreeGB(value any) string {
	if _, ok := value.(float64); !ok {
		return "download.minFreeGB must be a number from 0 to 1048576"
	}
	n := number(value, -1)
	if n < 0 || n > maxMinFreeGB || math.IsNaN(n) {
		return "download.minFreeGB must be a number from 0 to 1048576"
	}
	return ""
}

// applyDiskGuard runs with every download-settings apply (start-up and each
// settings save), so a new threshold takes effect without a restart.
func (a *App) applyDiskGuard(download map[string]any) {
	if a.monitor == nil {
		return
	}
	a.monitor.SetDiskListener(a.publishDiskStatus)
	minFree := uint64(minFreeGBFromConfig(download) * (1 << 30))
	a.monitor.SetDiskGuard(a.downloadsDir, minFree, diskFreeBytes)
}

func (a *App) publishDiskStatus(st engine.DiskStatus) {
	if a.output != nil {
		switch {
		case st.Paused:
			fmt.Fprintf(a.output, "Download queue paused (%s): %s free, %s required\n", st.Reason, formatBytes(int64(min(st.FreeBytes, math.MaxInt64))), formatBytes(int64(min(st.ResumeBytes, math.MaxInt64))))
		default:
			fmt.Fprintf(a.output, "Download queue resumed: %s free\n", formatBytes(int64(min(st.FreeBytes, math.MaxInt64))))
		}
	}
	a.broadcastDiskStatus(st)
	if st.Paused {
		a.wakeTrash() // the trash makes room first
	}
}

func (a *App) broadcastDiskStatus(st engine.DiskStatus) {
	if a.hub != nil {
		a.hub.Broadcast(ws.Event{Type: "queue_disk_status", Payload: st})
	}
}

func (a *App) handleQueueDiskStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.monitor.DiskStatus())
}

// handleQueueDiskRecheck measures free space now ("Check again"); with
// {"force":true} it resumes even below the threshold ("Resume anyway").
func (a *App) handleQueueDiskRecheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	if r.ContentLength > 0 {
		if err := decodeBody(w, r, &body); err != nil {
			return
		}
	}
	// A state change already went out through the listener; send the fresh
	// measurement as well so every open page updates its banner.
	st := a.monitor.RecheckDisk(body.Force)
	a.broadcastDiskStatus(st)
	writeJSON(w, http.StatusOK, st)
}
