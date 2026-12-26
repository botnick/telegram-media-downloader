package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

type processingAttempt struct {
	ID            int64  `json:"id"`
	GroupID       string `json:"groupId"`
	GroupName     string `json:"groupName"`
	MessageID     int64  `json:"messageId"`
	FileName      string `json:"fileName"`
	FileSize      int64  `json:"fileSize"`
	Origin        string `json:"origin"`
	Outcome       string `json:"outcome"`
	Reason        string `json:"reason"`
	Forward       string `json:"forwardStatus"`
	ForwardReason string `json:"forwardReason"`
	DeleteStatus  string `json:"deleteStatus"`
	DeleteReason  string `json:"deleteReason"`
	LocalDeleted  bool   `json:"localDeleted"`
	CreatedAt     int64  `json:"createdAt"`
}

func (a *App) startProcessingAttempt(ctx context.Context, item download.Item, origin string) (int64, error) {
	var id int64
	err := a.db.Writer.QueryRowContext(ctx, `INSERT INTO tgdl_processing_attempts(group_id,group_name,message_id,file_name,file_size,origin,media_key,created_at)
		VALUES(?,?,?,?,?,?,?,?) RETURNING id`, item.GroupID, item.GroupName, item.MessageID, item.Name, item.Identity.Size, origin, item.Identity.Kind+":"+item.Identity.ID, time.Now().UnixMilli()).Scan(&id)
	if err == nil {
		a.notifyProcessingHistory()
	}
	return id, err
}

func (a *App) finishProcessingAttempt(ctx context.Context, id int64, outcome, reason, hash, forward string, deleteAfter ...bool) error {
	deleteStatus := "not_requested"
	if len(deleteAfter) > 0 && deleteAfter[0] {
		deleteStatus = "pending"
	}
	now := time.Now().UnixMilli()
	_, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET outcome=?,reason=?,media_hash=?,forward_status=?,local_delete_status=?,
		completed_at=CASE WHEN ?='pending' THEN 0 ELSE ? END,
		downloaded_at=CASE WHEN ?='downloaded' AND downloaded_at=0 THEN ? ELSE downloaded_at END WHERE id=?`, outcome, reason, hash, forward, deleteStatus, forward, now, outcome, now, id)
	if err == nil {
		a.notifyProcessingHistory()
	}
	return err
}

// notifyProcessingHistory tells admin pages the history changed. Every
// download writes history twice, so the event is coalesced to one per second
// instead of competing with download events in each client's queue.
func (a *App) notifyProcessingHistory() {
	if a.hub == nil || !a.historyNotifyPending.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(time.Second, func() {
		a.historyNotifyPending.Store(false)
		a.hub.Broadcast(ws.Event{Type: "processing_history_changed", Flat: true, Roles: []string{"admin"}})
	})
}

const (
	// Processing history is a diagnostic log, not the library: keep 30 days
	// and at most 200k attempts so it cannot grow with the archive.
	processingHistoryMaxAge  = 30 * 24 * time.Hour
	processingHistoryMaxRows = 200_000
	processingHistoryBatch   = 5000
)

func (a *App) runProcessingHistoryPruner(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if _, err := a.pruneProcessingHistory(ctx, time.Now()); err != nil && ctx.Err() == nil && a.output != nil {
			fmt.Fprintf(a.output, "Processing history cleanup failed: %v\n", err)
		}
		timer.Reset(6 * time.Hour)
	}
}

// pruneProcessingHistory deletes old attempts in small batches so the single
// writer is never held for long. Attempts a forward job still points at stay.
func (a *App) pruneProcessingHistory(ctx context.Context, now time.Time) (int64, error) {
	var cutoff int64
	err := a.db.Reader.QueryRowContext(ctx, `SELECT MAX(
		COALESCE((SELECT id FROM tgdl_processing_attempts WHERE created_at<? ORDER BY id DESC LIMIT 1),0),
		COALESCE((SELECT id FROM tgdl_processing_attempts ORDER BY id DESC LIMIT 1 OFFSET ?),0))`, now.Add(-processingHistoryMaxAge).UnixMilli(), processingHistoryMaxRows).Scan(&cutoff)
	if err != nil || cutoff == 0 {
		return 0, err
	}
	var removed int64
	for ctx.Err() == nil {
		result, err := a.db.Writer.ExecContext(ctx, `DELETE FROM tgdl_processing_attempts WHERE id IN (
			SELECT p.id FROM tgdl_processing_attempts p WHERE p.id<=? AND NOT EXISTS (
				SELECT 1 FROM tgdl_forward_queue q WHERE q.history_id=p.id AND q.status IN ('pending','processing','failed','interrupted','uncertain'))
			ORDER BY p.id LIMIT ?)`, cutoff, processingHistoryBatch)
		if err != nil {
			return removed, err
		}
		n, _ := result.RowsAffected()
		removed += n
		if n < processingHistoryBatch {
			break
		}
	}
	if removed > 0 {
		a.notifyProcessingHistory()
	}
	return removed, ctx.Err()
}

func (a *App) failProcessingAttempt(ctx context.Context, id int64, cause error) error {
	outcome, reason := "failed", cause.Error()
	if errors.Is(cause, context.Canceled) {
		outcome, reason = "interrupted", "processing cancelled (context canceled)"
	}
	return errors.Join(cause, a.finishProcessingAttempt(ctx, id, outcome, reason, "", "not_applicable"))
}

func (a *App) finishProcessingForward(ctx context.Context, id int64, status string) {
	if id == 0 {
		return
	}
	_, _ = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET forward_status=?,local_delete_status=CASE WHEN ?<>'forwarded' AND local_delete_status='pending' THEN 'not_performed' ELSE local_delete_status END,completed_at=? WHERE id=?`, status, status, time.Now().UnixMilli(), id)
	a.notifyProcessingHistory()
}

func (a *App) failProcessingForward(ctx context.Context, id int64, cause error) {
	if id != 0 {
		_, _ = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET forward_status='failed',forward_reason=?,completed_at=? WHERE id=?`, cause.Error(), time.Now().UnixMilli(), id)
		a.notifyProcessingHistory()
	}
}

func (a *App) markProcessingDeleted(ctx context.Context, id int64) {
	if id != 0 {
		_, _ = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET local_deleted=1,local_delete_status='deleted',local_delete_reason='' WHERE id=?`, id)
		a.notifyProcessingHistory()
	}
}

func (a *App) setProcessingDeleteStatus(ctx context.Context, id int64, status, reason string) {
	if id != 0 {
		_, _ = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET local_delete_status=?,local_delete_reason=? WHERE id=?`, status, reason, id)
		a.notifyProcessingHistory()
	}
}

func registerProcessingHistoryRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/maintenance/processing-history", a.requireAdmin(http.HandlerFunc(a.handleProcessingHistory)))
	mux.Handle("POST /api/maintenance/processing-history/retry", a.requireAdmin(http.HandlerFunc(a.handleProcessingHistoryRetry)))
}

// processingOutcomes maps the outcome filter names the API accepts (#147) to
// the stored outcome values.
var processingOutcomes = map[string]string{
	"downloaded": "downloaded", "reused": "reused", "duplicate": "duplicate_skipped", "duplicate_skipped": "duplicate_skipped",
	"skipped": "duplicate_skipped", "failed": "failed", "interrupted": "interrupted", "processing": "processing",
}

// processingHistoryFilter builds the WHERE clause shared by the stats and
// the rows. The outcome filter applies to rows only, so the stat tiles keep
// showing the breakdown of the current chat / search / date window.
func processingHistoryFilter(q url.Values) (base string, baseArgs []any, rows string, rowArgs []any, err error) {
	conds := []string{}
	if groupID := strings.TrimSpace(q.Get("groupId")); groupID != "" {
		conds, baseArgs = append(conds, "group_id=?"), append(baseArgs, groupID)
	}
	if text := strings.TrimSpace(q.Get("q")); text != "" {
		if len(text) > 200 {
			return "", nil, "", nil, errors.New("q is too long")
		}
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%"
		match := `(file_name LIKE ? ESCAPE '\' OR group_name LIKE ? ESCAPE '\' OR group_id=?`
		baseArgs = append(baseArgs, like, like, text)
		if id, e := strconv.ParseInt(strings.TrimPrefix(text, "#"), 10, 64); e == nil {
			match += " OR message_id=?"
			baseArgs = append(baseArgs, id)
		}
		conds = append(conds, match+")")
	}
	for _, bound := range []struct{ key, op string }{{"since", ">="}, {"until", "<"}} {
		raw := strings.TrimSpace(q.Get(bound.key))
		if raw == "" {
			continue
		}
		var ms int64
		if n, e := strconv.ParseInt(raw, 10, 64); e == nil && n > 1e11 {
			ms = n // already milliseconds
		} else {
			seconds, e := historyDateBound(raw)
			if e != nil {
				return "", nil, "", nil, fmt.Errorf("%s: %w", bound.key, e)
			}
			ms = seconds * 1000
		}
		conds, baseArgs = append(conds, "created_at"+bound.op+"?"), append(baseArgs, ms)
	}
	if len(conds) > 0 {
		base = " WHERE " + strings.Join(conds, " AND ")
	}
	rows, rowArgs = base, append([]any{}, baseArgs...)
	if raw := strings.TrimSpace(q.Get("outcome")); raw != "" {
		seen := map[string]bool{}
		marks := []string{}
		for _, name := range strings.Split(raw, ",") {
			value, ok := processingOutcomes[strings.TrimSpace(name)]
			if !ok {
				return "", nil, "", nil, fmt.Errorf("unknown outcome %q", strings.TrimSpace(name))
			}
			if !seen[value] {
				seen[value] = true
				marks, rowArgs = append(marks, "?"), append(rowArgs, value)
			}
		}
		cond := "outcome IN (" + strings.Join(marks, ",") + ")"
		if rows == "" {
			rows = " WHERE " + cond
		} else {
			rows += " AND " + cond
		}
	}
	return base, baseArgs, rows, rowArgs, nil
}

func (a *App) handleProcessingHistory(w http.ResponseWriter, r *http.Request) {
	where, args, rowWhere, rowArgs, err := processingHistoryFilter(r.URL.Query())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var stats struct {
		Attempts      int64 `json:"attempts"`
		Downloaded    int64 `json:"downloaded"`
		Reused        int64 `json:"reused"`
		Duplicates    int64 `json:"duplicates"`
		Failed        int64 `json:"failed"`
		Forwarded     int64 `json:"forwarded"`
		ForwardFailed int64 `json:"forwardFailed"`
		Deleted       int64 `json:"deleted"`
		DeleteFailed  int64 `json:"deleteFailed"`
		UniqueFiles   int64 `json:"uniqueFiles"`
	}
	query := `SELECT COUNT(*),COALESCE(SUM(outcome='downloaded'),0),COALESCE(SUM(outcome='reused'),0),COALESCE(SUM(outcome='duplicate_skipped'),0),
		COALESCE(SUM(outcome='failed'),0),COALESCE(SUM(forward_status='forwarded'),0),COALESCE(SUM(forward_status='failed'),0),COALESCE(SUM(local_deleted),0),COALESCE(SUM(local_delete_status='failed'),0),
		COUNT(DISTINCT CASE WHEN outcome IN ('downloaded','reused','duplicate_skipped') THEN
			CASE WHEN media_hash<>'' THEN 'sha256:'||media_hash ELSE 'telegram:'||media_key END END)
		FROM tgdl_processing_attempts` + where
	if err := a.db.Reader.QueryRowContext(r.Context(), query, args...).Scan(&stats.Attempts, &stats.Downloaded, &stats.Reused, &stats.Duplicates, &stats.Failed, &stats.Forwarded, &stats.ForwardFailed, &stats.Deleted, &stats.DeleteFailed, &stats.UniqueFiles); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	limit, offset := 100, 0
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 500)
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && n > 0 {
		offset = n
	}
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT id,group_id,group_name,message_id,file_name,file_size,origin,outcome,reason,forward_status,forward_reason,local_delete_status,local_delete_reason,local_deleted,created_at
		FROM tgdl_processing_attempts`+rowWhere+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(rowArgs, limit, offset)...)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	defer rows.Close()
	items := make([]processingAttempt, 0, limit)
	for rows.Next() {
		var item processingAttempt
		var deleted int
		if err := rows.Scan(&item.ID, &item.GroupID, &item.GroupName, &item.MessageID, &item.FileName, &item.FileSize, &item.Origin, &item.Outcome, &item.Reason, &item.Forward, &item.ForwardReason, &item.DeleteStatus, &item.DeleteReason, &deleted, &item.CreatedAt); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
			return
		}
		item.LocalDeleted = deleted != 0
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	rows.Close()
	groups, err := a.db.Reader.QueryContext(r.Context(), `SELECT group_id,MAX(group_name) FROM tgdl_processing_attempts GROUP BY group_id ORDER BY MAX(group_name),group_id`)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	type groupOption struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	groupList := []groupOption{}
	for groups.Next() {
		var group groupOption
		if err := groups.Scan(&group.ID, &group.Name); err != nil {
			groups.Close()
			writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
			return
		}
		groupList = append(groupList, group)
	}
	if err := groups.Err(); err != nil {
		groups.Close()
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	groups.Close()
	var total int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM tgdl_processing_attempts`+rowWhere, rowArgs...).Scan(&total); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Unable to read processing history")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": stats, "items": items, "groups": groupList, "total": total, "limit": limit, "offset": offset})
}

// handleProcessingHistoryRetry downloads chosen history rows again (#147).
// A failed queue row that still holds its message is simply requeued; any
// other message is read from Telegram again and queued like a pasted
// message link (repair, so a completed file is re-checked too).
func (a *App) handleProcessingHistoryRetry(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []struct {
			GroupID   any `json:"groupId"`
			MessageID any `json:"messageId"`
		} `json:"items"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if len(body.Items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "items required")
		return
	}
	if len(body.Items) > 500 {
		writeJSONError(w, http.StatusBadRequest, "At most 500 items may be retried at once")
		return
	}
	type retryItem struct {
		groupID   string
		messageID int64
	}
	items := make([]retryItem, 0, len(body.Items))
	seen := map[string]bool{}
	for _, raw := range body.Items {
		groupID := strings.TrimSpace(toString(raw.GroupID))
		messageID, err := strconv.ParseInt(strings.TrimSpace(toString(raw.MessageID)), 10, 64)
		if groupID == "" || err != nil || messageID == 0 {
			writeJSONError(w, http.StatusBadRequest, "each item needs groupId and messageId")
			return
		}
		key := groupID + "_" + strconv.FormatInt(messageID, 10)
		if !seen[key] {
			seen[key] = true
			items = append(items, retryItem{groupID, messageID})
		}
	}
	done, ok := a.beginMaintenance()
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Server is shutting down")
		return
	}
	defer done()
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	defer cancel()
	r = r.WithContext(ctx)
	results := make([]map[string]any, 0, len(items))
	queued := 0
	var telegramReady error
	checked := false
	var epoch uint64
	drain := false
	defer func() {
		if drain {
			a.startHistoryDrain(true)
		}
	}()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, item := range items {
		key := item.groupID + "_" + strconv.FormatInt(item.messageID, 10)
		result := map[string]any{"groupId": item.groupID, "messageId": item.messageID, "ok": false}
		results = append(results, result)
		if chatCompleted(configuredGroupByID(cfg, item.groupID)) {
			result["error"], result["code"] = errChatCompleted.Error(), chatCompletedCode
			continue
		}
		retried, err := a.monitor.RetryJob(ctx, key)
		if errors.Is(err, engine.ErrEngineNotRunning) {
			if retried, err = engine.RetryFailed(ctx, a.db.Writer, item.groupID, item.messageID); retried {
				drain = true
			}
		}
		if err == nil && retried {
			result["ok"], result["via"] = true, "queue"
			queued++
			queueChanged(a, map[string]any{"op": "retry", "key": key})
			continue
		}
		if item.messageID < 1 || item.messageID > math.MaxInt32 {
			result["error"] = "This item can only be retried while its failed queue entry exists"
			continue
		}
		if !checked {
			checked = true
			epoch, telegramReady = a.processingRetryReady(ctx)
			// Also covers batches that only started a jobs-only pool.
			drain = drain || telegramReady == nil
		}
		if telegramReady != nil {
			result["error"] = telegramReady.Error()
			continue
		}
		link := telegram.MessageLink{ChatRef: item.groupID, MessageID: int(item.messageID)}
		if err := a.acceptMessageURL(r, link, result, epoch); err != nil {
			result["error"] = err.Error()
			continue
		}
		result["via"] = "telegram"
		if result["ok"] == true {
			queued++
		} else {
			// Already waiting in the queue: nothing new to add.
			result["ok"], result["alreadyQueued"] = true, true
		}
		delete(result, "group")
		delete(result, "mediaType")
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "queued": queued, "results": results})
}

// processingRetryReady mirrors POST /api/download/url's preconditions.
func (a *App) processingRetryReady(ctx context.Context) (uint64, error) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return 0, err
	}
	api, _ := cfg["telegram"].(map[string]any)
	if number(api["apiId"], 0) <= 0 || strings.TrimSpace(toString(api["apiHash"])) == "" {
		return 0, errors.New("Telegram API credentials not configured")
	}
	saved, err := telegram.SavedSessions(a.dataDir)
	if err != nil {
		return 0, err
	}
	if len(saved) == 0 {
		return 0, errors.New("No Telegram accounts loaded")
	}
	return a.urlPurgeCheckpoint()
}
