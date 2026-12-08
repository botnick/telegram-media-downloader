package engine

import (
	"errors"
	"sort"
	"strconv"
	"time"
)

// JobObserver receives the live per-download events of the dashboard queue.
// Payloads use the /api/queue/snapshot row shape:
//   - download_start: a worker picked the job up.
//   - download_requeued: the job went back to the queue (retry, flood wait,
//     cancelled attempt) without a final result.
//   - download_error: the job failed for good ({job, error}).
//
// Completion is announced by the sink (download_complete). Progress is
// pulled with ActiveProgress, so a busy transfer never floods the hub.
type JobObserver func(eventType string, payload map[string]any)

func (c *Controller) SetJobObserver(observer JobObserver) {
	c.mu.Lock()
	c.jobObserver = observer
	c.mu.Unlock()
}

func (c *Controller) emitJob(eventType string, payload map[string]any) {
	c.mu.Lock()
	observer := c.jobObserver
	c.mu.Unlock()
	if observer != nil {
		observer(eventType, payload)
	}
}

func queueKey(groupID string, messageID int64) string {
	return groupID + "_" + strconv.FormatInt(messageID, 10)
}

func workPayload(w *Work) map[string]any {
	return map[string]any{
		"key": queueKey(w.GroupID, w.MessageID), "groupId": w.GroupID, "groupName": w.GroupName,
		"mediaType": w.MediaType, "messageId": w.MessageID, "fileName": w.FileName, "fileSize": w.FileSize,
		"accountId": w.AccountID, "addedAt": w.CreatedAt, "origin": w.Origin,
	}
}

// fillTransfer writes received, bps, progress and eta for one running job.
func (s *transferStats) fillTransfer(item map[string]any, size int64) {
	received := s.received.Load()
	elapsed := time.Since(s.started).Seconds()
	bps := int64(float64(received) / max(elapsed, 0.001))
	item["received"] = received
	item["bps"] = bps
	if size > 0 {
		item["progress"] = min(100, float64(received)*100/float64(size))
	}
	if bps > 0 {
		item["eta"] = max(size-received, 0) / bps
	}
}

// ActiveProgress returns one download_progress payload per running job, in
// a stable order. It reads memory only, so it is cheap to call every second.
func (c *Controller) ActiveProgress() []map[string]any {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run == nil {
		return nil
	}
	run.mu.Lock()
	stats := make([]*transferStats, 0, len(run.progress))
	for _, s := range run.progress {
		if s.key != "" {
			stats = append(stats, s)
		}
	}
	run.mu.Unlock()
	sort.Slice(stats, func(i, j int) bool { return stats[i].key < stats[j].key })
	out := make([]map[string]any, 0, len(stats))
	for _, s := range stats {
		item := map[string]any{"key": s.key, "total": s.size, "progress": 0, "eta": nil}
		s.fillTransfer(item, s.size)
		out = append(out, item)
	}
	return out
}

// emitFinished tells the dashboard how an attempt ended. A successful job
// that the sink already announced with download_complete is left alone by
// the dashboard; download_finished covers sinks that finish without it
// (forward-only work, deduplicated files).
func (c *Controller) emitFinished(w *Work, cause error, requeued bool) {
	key := queueKey(w.GroupID, w.MessageID)
	switch {
	case requeued:
		c.emitJob("download_requeued", map[string]any{"key": key})
	case cause == nil:
		c.emitJob("download_finished", map[string]any{"key": key})
	case errors.Is(cause, errFiltered):
		c.emitJob("download_skipped", map[string]any{"key": key})
	default:
		c.emitJob("download_error", map[string]any{"job": workPayload(w), "error": cause.Error()})
	}
}
