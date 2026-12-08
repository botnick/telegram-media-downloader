package app

import (
	"context"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// The download engine reports job transitions; the dashboard queue applies
// them to its rows. Progress is sampled once a second (see
// pushDownloadProgress) instead of per received chunk.
func (a *App) relayJobEvent(eventType string, payload map[string]any) {
	a.hub.Broadcast(ws.Event{Type: eventType, Payload: payload})
}

// pushDownloadProgress sends one download_progress frame per running job as
// a single hub slot, so a busy client that drops a tick catches up on the
// next one instead of losing a job's progress for good.
func (a *App) pushDownloadProgress(ctx context.Context) error {
	if a.monitor == nil {
		return nil
	}
	items := a.monitor.ActiveProgress()
	if len(items) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	events := make([]ws.Event, len(items))
	for i, item := range items {
		events[i] = ws.Event{Type: "download_progress", Payload: item}
	}
	a.hub.BroadcastBatch(events)
	return nil
}
