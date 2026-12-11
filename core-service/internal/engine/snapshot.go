package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"sort"
	"sync/atomic"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

type transferStats struct {
	started  time.Time
	received atomic.Int64
	key      string // queue row key; empty in tests that only count bytes
	size     int64
}
type trackedTransport struct {
	telegram.MediaDownloader
	stats     *transferStats
	total     *atomic.Int64
	bandwidth *bandwidthLimiter
	budget    *attemptBudget
}
type trackedWriter struct {
	io.Writer
	stats     *transferStats
	total     *atomic.Int64
	ctx       context.Context
	bandwidth *bandwidthLimiter
	budget    *attemptBudget
}

func (w trackedWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := len(p)
		if w.bandwidth != nil {
			w.budget.pause()
			var err error
			n, err = w.bandwidth.take(w.ctx, n)
			w.budget.resume()
			if err != nil {
				return total, err
			}
		}
		written, err := w.Writer.Write(p[:n])
		w.stats.received.Add(int64(written))
		if w.total != nil {
			w.total.Add(int64(written))
		}
		total += written
		if err == nil && written != n {
			err = io.ErrShortWrite
		}
		if err != nil {
			return total, err
		}
		p = p[n:]
	}
	return total, nil
}
func (t trackedTransport) DownloadMedia(ctx context.Context, a telegram.Attachment, w io.Writer) error {
	return t.MediaDownloader.DownloadMedia(ctx, a, trackedWriter{Writer: w, stats: t.stats, total: t.total, ctx: ctx, bandwidth: t.bandwidth, budget: t.budget})
}

// Snapshot exposes only dashboard fields. Serialized Telegram messages,
// access hashes and file references must never appear in this response.
func (c *Controller) Snapshot(ctx context.Context) (map[string]any, error) {
	status, err := c.Status(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	active, queued, recent := []map[string]any{}, []map[string]any{}, []map[string]any{}
	// The queued view lists the next 1000 jobs in the order the engine will
	// start them; queuePos carries that order to the dashboard.
	order, orderArgs := c.work.claimOrder(time.Now())
	nextSQL := `SELECT id FROM tgdl_work WHERE status='pending' ORDER BY paused,` + order + ` LIMIT 1000`
	positions := map[int64]int{}
	posRows, err := c.reader.QueryContext(ctx, nextSQL, orderArgs...)
	if err != nil {
		return nil, err
	}
	for posRows.Next() {
		var id int64
		if err = posRows.Scan(&id); err != nil {
			posRows.Close()
			return nil, err
		}
		positions[id] = len(positions) + 1
	}
	if err = posRows.Close(); err != nil {
		return nil, err
	}
	// Active workers <=64; pending and history views are independently bounded.
	rows, err := c.reader.QueryContext(ctx, `SELECT id,group_id,group_name,message_id,media_type,file_name,file_size,account_id,status,paused,created_at,updated_at,error,origin,priority,
 (SELECT forward_status FROM tgdl_processing_attempts WHERE group_id=tgdl_work.group_id AND message_id=tgdl_work.message_id ORDER BY id DESC LIMIT 1),
 (SELECT local_delete_status FROM tgdl_processing_attempts WHERE group_id=tgdl_work.group_id AND message_id=tgdl_work.message_id ORDER BY id DESC LIMIT 1),
 (SELECT local_deleted FROM tgdl_processing_attempts WHERE group_id=tgdl_work.group_id AND message_id=tgdl_work.message_id ORDER BY id DESC LIMIT 1),
 (SELECT file_path FROM downloads WHERE group_id=tgdl_work.group_id AND message_id=tgdl_work.message_id LIMIT 1)
 FROM tgdl_work WHERE status='processing' OR id IN (`+nextSQL+`)
 OR id IN (SELECT id FROM tgdl_work WHERE status IN ('completed','failed','skipped') ORDER BY updated_at DESC LIMIT 100)
 ORDER BY CASE WHEN status='pending' THEN id ELSE -updated_at END,id DESC`, orderArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, msg, size, added, updated, priority int64
		var group, name, media, file, account, state, origin string
		var paused bool
		var detail, forwardStatus, deleteStatus, filePath sql.NullString
		var locallyDeleted sql.NullInt64
		if err = rows.Scan(&id, &group, &name, &msg, &media, &file, &size, &account, &state, &paused, &added, &updated, &detail, &origin, &priority, &forwardStatus, &deleteStatus, &locallyDeleted, &filePath); err != nil {
			return nil, err
		}
		item := map[string]any{"key": queueKey(group, msg), "groupId": group, "groupName": name, "mediaType": media, "messageId": msg, "fileName": file, "fileSize": size, "accountId": account, "accountName": nil, "addedAt": added, "origin": origin, "progress": 0, "received": 0, "total": size, "bps": 0, "eta": nil, "priority": priority}
		if forwardStatus.Valid {
			item["forwardStatus"] = forwardStatus.String
		} else if origin == "live" {
			item["forwardStatus"] = "not_applicable"
		}
		if deleteStatus.Valid {
			item["deleteStatus"] = deleteStatus.String
		}
		if locallyDeleted.Valid {
			item["localDeleted"] = locallyDeleted.Int64 != 0
		}
		if filePath.Valid {
			item["filePath"] = filePath.String
		}
		switch state {
		case "processing":
			item["status"] = "active"
			if paused {
				item["status"] = "paused"
			}
			if run != nil {
				run.mu.Lock()
				stats := run.progress[id]
				run.mu.Unlock()
				if stats != nil {
					stats.fillTransfer(item, size)
				}
			}
			active = append(active, item)
		case "pending":
			item["status"] = "queued"
			if paused {
				item["status"] = "paused"
			}
			if pos, ok := positions[id]; ok {
				item["queuePos"] = pos
			}
			queued = append(queued, item)
		default:
			item["status"] = "failed"
			if state == "skipped" {
				item["status"] = "cancelled"
			}
			item["finishedAt"] = updated
			if state == "completed" {
				item["status"] = "done"
				item["progress"] = 100
				item["received"] = size
			}
			if detail.Valid {
				item["error"] = detail.String
			}
			recent = append(recent, item)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(queued, func(i, j int) bool {
		pi, _ := queued[i]["queuePos"].(int)
		pj, _ := queued[j]["queuePos"].(int)
		return pi < pj
	})
	globalPaused, err := c.work.QueuePaused(ctx)
	if err != nil {
		return nil, err
	}
	pausedCount, err := c.work.PausedCount(ctx)
	if err != nil {
		return nil, err
	}
	if len(recent) == 0 {
		var historyJSON string
		if err := c.reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key='queue_history'`).Scan(&historyJSON); err == nil {
			var history []map[string]any
			if json.Unmarshal([]byte(historyJSON), &history) == nil {
				if len(history) > 100 {
					history = history[:100]
				}
				recent = history
			}
		}
	}
	var maxSpeed any
	if speed := c.bandwidth.limit(); speed > 0 {
		maxSpeed = speed
	}
	return map[string]any{"active": active, "queued": queued, "recent": recent, "globalPaused": globalPaused, "pausedCount": pausedCount, "workers": status["workers"], "pending": status["queue"], "engineRunning": status["state"] == "running", "maxSpeed": maxSpeed}, nil
}

// QueuePaused reports whether the download queue is paused.
func (c *Controller) QueuePaused(ctx context.Context) (bool, error) { return c.work.QueuePaused(ctx) }
