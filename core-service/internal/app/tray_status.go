package app

import (
	"context"
	"errors"
)

// TrayStatus is what the Windows notification-area icon shows (#139).
// It is read in-process, so the tray needs no dashboard login.
type TrayStatus struct {
	Engine         string // running, starting, stopping, stopped or error
	EngineError    string
	Active, Queued int
	Paused         bool  // the download queue is paused
	BytesPerSecond int64 // all running downloads together
	Backfills      int   // history backfills running
	Forwards       int   // forward jobs pending or running
	Backups        int   // backup uploads pending or running
	Maintenance    bool  // a maintenance job or archive move is running
	KeepAwake      bool  // the server is holding the computer awake
}

func (a *App) TrayStatus(ctx context.Context) (TrayStatus, error) {
	var s TrayStatus
	status, err := a.monitor.Status(ctx)
	if err != nil {
		return s, err
	}
	s.Engine, _ = status["state"].(string)
	if msg, ok := status["error"].(string); ok {
		s.EngineError = msg
	}
	s.Active = intOf(status["active"])
	s.Queued = intOf(status["queue"])
	for _, item := range a.monitor.ActiveProgress() {
		if bps, ok := item["bps"].(int64); ok && bps > 0 {
			s.BytesPerSecond += bps
		}
	}
	if s.Paused, err = a.monitor.QueuePaused(ctx); err != nil {
		return s, err
	}
	err = a.db.Reader.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM tgdl_history_jobs WHERE state='running'),
		(SELECT COUNT(*) FROM tgdl_forward_queue WHERE status IN ('pending','processing')),
		(SELECT COUNT(*) FROM backup_jobs WHERE status IN ('pending','uploading'))`).Scan(&s.Backfills, &s.Forwards, &s.Backups)
	if err != nil {
		return s, err
	}
	a.archiveJobs.mu.Lock()
	archiving := a.archiveJobs.status.Running
	a.archiveJobs.mu.Unlock()
	s.Maintenance = archiving || a.maintenanceActive.Load() > 0
	a.power.mu.Lock()
	s.KeepAwake = a.power.hold != nil
	a.power.mu.Unlock()
	return s, nil
}

func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// SetDownloadsPaused pauses or resumes the download queue, as the
// dashboard's Pause downloads / Resume downloads buttons do.
func (a *App) SetDownloadsPaused(ctx context.Context, paused bool) error {
	var err error
	op := "download-resume"
	if paused {
		err, op = a.monitor.PauseAll(ctx), "download-pause"
	} else {
		err = a.monitor.ResumeAll(ctx)
	}
	if err != nil {
		return err
	}
	queueChanged(a, map[string]any{"op": op})
	return nil
}

// RestartEngine stops and starts monitoring on the server's own context,
// like the dashboard's Restart button.
func (a *App) RestartEngine() error {
	launched := a.launchMaintenance(func() {
		a.monitorOp.Lock()
		defer a.monitorOp.Unlock()
		err := a.monitor.Stop(a.ctx)
		if err == nil {
			err = a.startMonitor(a.ctx)
		}
		if err == nil {
			err = a.setAutoStart(a.ctx, true)
		}
		if err != nil {
			a.logf("engine restart failed: %v", err)
		}
	})
	if !launched {
		return errors.New("Server is stopping")
	}
	return nil
}
