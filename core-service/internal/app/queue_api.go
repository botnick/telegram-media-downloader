package app

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

func registerQueueRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("POST /api/queue/download/pause", a.requireAdmin(http.HandlerFunc(a.handleDownloadQueuePause)))
	mux.Handle("POST /api/queue/download/resume", a.requireAdmin(http.HandlerFunc(a.handleDownloadQueueResume)))
	mux.Handle("POST /api/queue/pause-all", a.requireAdmin(http.HandlerFunc(a.handleQueuePauseAll)))
	mux.Handle("POST /api/queue/resume-all", a.requireAdmin(http.HandlerFunc(a.handleQueueResumeAll)))
	mux.Handle("POST /api/queue/cancel-all", a.requireAdmin(http.HandlerFunc(a.handleQueueCancelAll)))
	mux.Handle("POST /api/queue/clear-finished", a.requireAdmin(http.HandlerFunc(a.handleQueueClearFinished)))
	mux.Handle("POST /api/queue/{key}/pause", a.requireAdmin(http.HandlerFunc(a.handleQueuePause)))
	mux.Handle("POST /api/queue/{key}/resume", a.requireAdmin(http.HandlerFunc(a.handleQueueResume)))
	mux.Handle("POST /api/queue/{key}/cancel", a.requireAdmin(http.HandlerFunc(a.handleQueueCancel)))
	mux.Handle("POST /api/queue/{key}/priority", a.requireAdmin(http.HandlerFunc(a.handleQueuePriority)))
	mux.Handle("POST /api/queue/{key}/retry", a.requireAdmin(http.HandlerFunc(a.handleQueueRetry)))
	mux.Handle("POST /api/queue/batch", a.requireAdmin(http.HandlerFunc(a.handleQueueBatch)))
	mux.Handle("POST /api/queue/retry-all", a.requireAdmin(http.HandlerFunc(a.handleQueueRetryAll)))
	mux.Handle("GET /api/queue/finished", a.requireSession(http.HandlerFunc(a.handleQueueFinished)))
	registerDiskGuardRoutes(mux, a)
}

// handleQueueFinished pages finished jobs of one status, newest first:
// ?status=failed|cancelled|done&offset=0&limit=200 (limit <= 500). The
// snapshot carries only recent finished rows; the Queue page reads older
// ones from here (#147).
func (a *App) handleQueueFinished(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status == "" {
		status = "failed"
	}
	if !engine.ValidFinishedStatus(status) {
		writeJSONError(w, http.StatusBadRequest, "status must be failed, cancelled or done")
		return
	}
	offset, err := queueQueryInt(q.Get("offset"), 0)
	if err != nil || offset < 0 {
		writeJSONError(w, http.StatusBadRequest, "offset must be a non-negative integer")
		return
	}
	limit, err := queueQueryInt(q.Get("limit"), 200)
	if err != nil || limit < 1 || limit > 500 {
		writeJSONError(w, http.StatusBadRequest, "limit must be an integer from 1 to 500")
		return
	}
	items, total, err := a.monitor.FinishedPage(r.Context(), status, offset, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "queue read failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "items": items, "total": total, "offset": offset, "limit": limit, "hasMore": offset+len(items) < total})
}

func queueQueryInt(raw string, fallback int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func (a *App) handleDownloadQueuePause(w http.ResponseWriter, r *http.Request) {
	if err := a.monitor.PauseAll(r.Context()); err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "download-pause"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "bucket": "download", "paused": true})
}

func (a *App) handleDownloadQueueResume(w http.ResponseWriter, r *http.Request) {
	if err := a.monitor.ResumeAll(r.Context()); err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "download-resume"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "bucket": "download", "paused": false})
}

func writeQueueError(w http.ResponseWriter, err error) {
	if errors.Is(err, engine.ErrEngineNotRunning) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	writeJSONError(w, http.StatusInternalServerError, err.Error())
}

func queueChanged(a *App, payload map[string]any) {
	a.hub.Broadcast(ws.Event{Type: "queue_changed", Payload: payload})
}

func (a *App) handleQueuePauseAll(w http.ResponseWriter, r *http.Request) {
	if err := a.monitor.PauseAll(r.Context()); err != nil {
		writeQueueError(w, err)
		return
	}
	if err := a.setForwardQueuePaused(r.Context(), true); err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "pause-all"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (a *App) handleQueueResumeAll(w http.ResponseWriter, r *http.Request) {
	if err := a.monitor.ResumeAll(r.Context()); err != nil {
		writeQueueError(w, err)
		return
	}
	if err := a.setForwardQueuePaused(r.Context(), false); err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "resume-all"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (a *App) handleQueueCancelAll(w http.ResponseWriter, r *http.Request) {
	removed, err := a.monitor.CancelAllQueued(r.Context())
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "cancel-all", "removed": removed})
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "removed": removed})
}

func (a *App) handleQueueClearFinished(w http.ResponseWriter, r *http.Request) {
	if err := a.monitor.ClearFinished(r.Context()); err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "clear-finished"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func queueKey(r *http.Request) string { return strings.TrimSpace(r.PathValue("key")) }

func (a *App) handleQueuePause(w http.ResponseWriter, r *http.Request) {
	ok, err := a.monitor.PauseJob(r.Context(), queueKey(r))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "pause", "key": queueKey(r)})
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

func (a *App) handleQueueResume(w http.ResponseWriter, r *http.Request) {
	ok, err := a.monitor.ResumeJob(r.Context(), queueKey(r))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "resume", "key": queueKey(r)})
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

func (a *App) handleQueueCancel(w http.ResponseWriter, r *http.Request) {
	ok, err := a.monitor.CancelJob(r.Context(), queueKey(r))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "cancel", "key": queueKey(r)})
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

// handleQueuePriority sets one job's priority: {"priority":"high"|"normal"|"low"}.
func (a *App) handleQueuePriority(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Priority any `json:"priority"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	priority, valid := engine.ParsePriority(toString(body.Priority))
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "priority must be high, normal or low")
		return
	}
	ok, err := a.monitor.SetPriority(r.Context(), queueKey(r), priority)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "priority", "key": queueKey(r), "priority": priority})
	writeJSON(w, http.StatusOK, map[string]any{"success": ok})
}

func (a *App) handleQueueRetry(w http.ResponseWriter, r *http.Request) {
	// A completed chat's failed rows stay failed (#156): retrying them would
	// only turn them into skipped rows and lose them.
	if done, err := a.queueKeyCompleted(r.Context(), queueKey(r)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	} else if done {
		writeJSON(w, http.StatusConflict, map[string]any{"error": errChatCompleted.Error(), "code": chatCompletedCode})
		return
	}
	ok, err := a.monitor.RetryJob(r.Context(), queueKey(r))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Cannot retry: original job no longer in memory. Re-trigger from the source (link / backfill / monitor)."})
		return
	}
	queueChanged(a, map[string]any{"op": "retry", "key": queueKey(r)})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (a *App) handleQueueRetryAll(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	retried, err := a.monitor.RetryAll(r.Context(), completedGroupIDs(cfg)...)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	queueChanged(a, map[string]any{"op": "retry-all", "retried": retried})
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "retried": retried, "skipped": 0})
}

func (a *App) handleQueueBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys     []any  `json:"keys"`
		Action   string `json:"action"`
		Priority any    `json:"priority"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	// Priorities only reorder the stored queue; every other action needs
	// the running engine.
	if body.Action != "priority" {
		if err := a.monitor.RequireRunning(); err != nil {
			writeQueueError(w, err)
			return
		}
	}
	if len(body.Keys) == 0 {
		writeJSONError(w, http.StatusBadRequest, "keys must be a non-empty array")
		return
	}
	if len(body.Keys) > 1000 {
		writeJSONError(w, http.StatusBadRequest, "too many queue keys")
		return
	}
	priority := 0
	switch body.Action {
	case "pause", "resume", "cancel", "retry", "dismiss":
	case "priority":
		p, ok := engine.ParsePriority(toString(body.Priority))
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "priority must be high, normal or low")
			return
		}
		priority = p
	default:
		writeJSONError(w, http.StatusBadRequest, "action must be one of: pause, resume, cancel, retry, dismiss, priority")
		return
	}
	okCount := 0
	failed := make([]map[string]any, 0)
	var retryCfg map[string]any // loaded once, for "retry"
	for _, raw := range body.Keys {
		key := strings.TrimSpace(toString(raw))
		if key == "" {
			failed = append(failed, map[string]any{"key": raw, "reason": "empty key"})
			continue
		}
		var ok bool
		var err error
		switch body.Action {
		case "pause":
			ok, err = a.monitor.PauseJob(r.Context(), key)
		case "resume":
			ok, err = a.monitor.ResumeJob(r.Context(), key)
		case "cancel":
			ok, err = a.monitor.CancelJob(r.Context(), key)
		case "retry":
			if retryCfg == nil {
				if retryCfg, err = a.config.Load(r.Context()); err != nil {
					break
				}
			}
			if chatCompleted(configuredGroupByID(retryCfg, queueKeyGroup(key))) {
				failed = append(failed, map[string]any{"key": key, "reason": errChatCompleted.Error(), "code": chatCompletedCode})
				continue
			}
			if err == nil {
				ok, err = a.monitor.RetryJob(r.Context(), key)
			}
		case "dismiss":
			ok, err = a.monitor.DismissJob(r.Context(), key)
		case "priority":
			ok, err = a.monitor.SetPriority(r.Context(), key, priority)
		}
		if err != nil {
			writeQueueError(w, err)
			return
		}
		if ok {
			okCount++
		} else {
			failed = append(failed, map[string]any{"key": key, "reason": "not applicable"})
		}
	}
	event := map[string]any{"op": "batch", "action": body.Action, "ok": okCount, "failed": len(failed)}
	if body.Action == "priority" {
		event["priority"] = priority
	}
	queueChanged(a, event)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "ok": okCount, "failed": failed})
}
