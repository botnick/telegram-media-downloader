package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func (a *App) startHistoryWorker(id string) {
	a.historyMu.Lock()
	if a.historyCancel[id] != nil {
		a.historyMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.historyCancel[id] = cancel
	a.historyMu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		err := a.runHistoryRetrying(ctx, id, a.runHistory, historyRetryDelay)
		a.finishHistory(id, err)
		a.historyMu.Lock()
		delete(a.historyCancel, id)
		a.historyMu.Unlock()
		a.startHistoryDrain(false)
	}) {
		cancel()
		a.historyMu.Lock()
		delete(a.historyCancel, id)
		a.historyMu.Unlock()
	}
}

// historyRetryDelay is the wait before automatic retry n (1-based):
// 1, 2, 4, 8 minutes, then 15.
func historyRetryDelay(n int) time.Duration {
	if n > 4 {
		return 15 * time.Minute
	}
	return time.Minute << (n - 1)
}

// runHistoryRetrying runs a backfill and, when it stops on an error,
// starts it again from the saved cursor (#134): a forward queue held up
// by Telegram's limits used to end a long backfill with "made no
// progress" every 20–30k messages. advanced.history.autoRetries caps the
// failures in a row; a run that processed messages resets the count.
func (a *App) runHistoryRetrying(ctx context.Context, id string, run func(context.Context, string) error, wait func(int) time.Duration) error {
	failures := 0
	for {
		before, _ := a.historyCopy(id)
		err := run(ctx, id)
		if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || !historyRetryable(err) {
			return err
		}
		after, copyErr := a.historyCopy(id)
		if copyErr != nil {
			return err
		}
		if after.Processed > before.Processed {
			failures = 0
		}
		failures++
		limit := a.historyAutoRetries(ctx)
		if failures > limit {
			return err
		}
		delay := wait(failures)
		retry := &historyRetry{Attempt: failures, Max: limit, At: time.Now().Add(delay).UnixMilli(), Error: err.Error()}
		a.setHistoryRetry(id, retry)
		if a.output != nil {
			fmt.Fprintf(a.output, "history %s stopped (%v); retry %d of %d in %s\n", id, err, failures, limit, delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			a.setHistoryRetry(id, nil)
			return ctx.Err()
		case <-timer.C:
		}
		a.setHistoryRetry(id, nil)
	}
}

// historyRetryable: errors that a later run can get past. A removed,
// suspended or re-pinned chat needs the user.
func historyRetryable(err error) bool {
	for _, permanent := range []string{errHistoryStartChat.Error(), "history group was removed", "history group is suspended", errChatCompleted.Error(), "history group is pinned to another account", "history account changed", "history job missing", "history job no longer exists"} {
		if err.Error() == permanent {
			return false
		}
	}
	return true
}

func (a *App) historyAutoRetries(ctx context.Context) int {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return 0
	}
	return max(0, min(1000, int(number(objectAt(cfg, "advanced", "history")["autoRetries"], 5))))
}

func (a *App) setHistoryRetry(id string, retry *historyRetry) {
	a.historyMu.Lock()
	j := a.historyJobs[id]
	if j == nil {
		a.historyMu.Unlock()
		return
	}
	j.Retry = retry
	payload := map[string]any{"jobId": j.ID, "processed": j.Processed, "downloaded": j.Downloaded, "skipped": j.Processed - j.Downloaded, "urls": 0, "group": j.Group, "groupId": j.GroupID, "limit": j.Limit, "startedAt": j.StartedAt, "mode": j.Mode, "retry": retry}
	a.historyMu.Unlock()
	a.hub.Broadcast(ws.Event{Type: "history_progress", Flat: true, Payload: payload})
}

func (a *App) historyCopy(id string) (historyJob, error) {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	j := a.historyJobs[id]
	if j == nil {
		return historyJob{}, errors.New("history job no longer exists")
	}
	if j.Cancelled {
		return *j, context.Canceled
	}
	return *j, nil
}

func (a *App) runHistory(ctx context.Context, id string) error {
	a.monitorOp.Lock()
	// A purge can remove an uninitialized job while this worker waits for
	// monitorOp. Revalidate before opening any account clients.
	j, err := a.historyCopy(id)
	if err == nil {
		err = a.startTelegramEngine(ctx, false)
	}
	var session *engine.MessageSession
	if err == nil {
		session, err = a.monitor.OpenHistory(ctx, j.accountID)
	}
	a.monitorOp.Unlock()
	if err != nil {
		return err
	}
	defer session.Close()
	var dialog telegram.Dialog
	for {
		dialog, err = session.Resolve(j.query)
		if err == nil {
			break
		}
		waited, waitErr := waitHistoryFlood(ctx, err)
		if waitErr != nil {
			return waitErr
		}
		if !waited {
			return err
		}
	}
	if !j.initialized && j.startChat != "" {
		// A @username start link the request could not match from config.
		other, err := session.Resolve(j.startChat)
		if err != nil {
			return err
		}
		if other.ID != dialog.ID {
			return errHistoryStartChat
		}
	}
	if err = a.initializeHistory(ctx, id, session.AccountID, dialog); err != nil {
		return err
	}
	if current, e := a.historyCopy(id); e == nil && !j.initialized && current.RequeuedFailed > 0 {
		session.Wake(0)
	}
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	history := objectAt(cfg, "advanced", "history")
	cap := max(1, min(10000, int(number(history["backpressureCap"], 500))))
	stall := time.Duration(max(1, min(86400000, number(history["backpressureMaxWaitMs"], 15*60*1000)))) * time.Millisecond
	_, forwardAccount, scanRoute := scanRouteSettings(cfg, j.GroupID)
	forwardLimit := 0
	if scanRoute == "direct" || scanRoute == "both" {
		forwardLimit = a.forwarderConfig(ctx).queueSize
		if forwardAccount == "" {
			forwardAccount = a.monitor.DefaultAccountID()
		}
	}
	shortEvery := max(0, int(number(history["shortBreakEveryN"], 100)))
	longEvery := max(0, int(number(history["longBreakEveryN"], 1000)))
	lastProgress := time.Now()
	lastPending := -1
	lastForwardPending := -1
	lastReceived := a.monitor.BytesReceived()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		j, err = a.historyCopy(id)
		if err != nil {
			return err
		}
		if j.Limit != nil && j.Processed >= *j.Limit {
			return nil
		}
		pending, err := a.monitor.PendingManual(ctx)
		if err != nil {
			return err
		}
		forwardPending := 0
		if forwardLimit > 0 {
			if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM tgdl_forward_queue WHERE status IN ('pending','processing')`).Scan(&forwardPending); err != nil {
				return err
			}
		}
		// Progress is a shrinking queue or bytes still arriving: several
		// backfills feeding one queue with large files can keep it full for
		// longer than the stall window while downloads are healthy.
		received := a.monitor.BytesReceived()
		limit := cap
		if forwardLimit > 0 {
			limit = min(limit, forwardLimit)
		}
		if pending < lastPending || forwardPending < lastForwardPending || pending+forwardPending < limit || received != lastReceived {
			lastProgress = time.Now()
		}
		lastPending, lastForwardPending, lastReceived = pending, forwardPending, received
		if pending+forwardPending >= limit {
			if !a.monitor.DownloadsOpen() {
				lastProgress = time.Now() // waiting for the download hours
			}
			if time.Since(lastProgress) > stall {
				floodWaitUntil := a.monitor.AccountFloodWaitUntil(session.AccountID)
				if forwardAccount != "" {
					var blockedUntil int64
					_ = a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE((SELECT blocked_until FROM tgdl_forward_account_limits WHERE account_id=?),0)`, forwardAccount).Scan(&blockedUntil)
					if waitUntil := time.UnixMilli(blockedUntil); waitUntil.After(floodWaitUntil) {
						floodWaitUntil = waitUntil
					}
				}
				if floodWaitUntil.After(time.Now()) {
					lastProgress = time.Now()
				} else {
					return errors.New("history queue made no progress before the stall deadline")
				}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
				continue
			}
		}
		pageLimit := min(100, limit-pending-forwardPending)
		if j.Limit != nil {
			pageLimit = min(pageLimit, *j.Limit-j.Processed)
		}
		var page telegram.HistoryPage
		for lost := 0; ; {
			page, err = session.Page(dialog, telegram.HistoryRequest{OffsetID: j.cursor, MinID: j.minID, Limit: pageLimit, OffsetDate: int(j.OffsetDate), MinDate: int(j.MinDate), Oldest: j.Mode == historyModeFirst})
			if err == nil {
				break
			}
			waited, waitErr := waitHistoryFlood(ctx, err)
			if waitErr != nil {
				return waitErr
			}
			if !waited {
				// A page lost with its connection (#149) is asked again
				// here, before the run stops and waits minutes to restart.
				if lost >= len(historyPageRetryDelays) || !telegram.Transient(err) || ctx.Err() != nil {
					return err
				}
				if a.output != nil {
					fmt.Fprintf(a.output, "history %s: page lost with its connection (%v); asking again in %s\n", id, err, historyPageRetryDelays[lost])
				}
				timer := time.NewTimer(historyPageRetryDelays[lost])
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				lost++
			}
			lastProgress = time.Now()
		}
		// Message archive (#126): every message of the page, before the
		// media filters pick what to download.
		a.archiveHistoryPage(ctx, session.AccountID, page)
		a.albums.page(page.Messages, page.Done)
		for _, raw := range page.Messages {
			var target engine.Target
			allowed := false
			message, _ := raw.(*tg.Message)
			if message != nil {
				target, allowed, err = session.Filter(ctx, message, page.Entities)
				if err != nil {
					return err
				}
			}
			if err = a.checkpointHistory(ctx, id, session, raw.GetID(), message, target, allowed); err != nil {
				return err
			}
			current, e := a.historyCopy(id)
			if e != nil {
				return e
			}
			if current.Limit == nil || current.Processed < *current.Limit {
				pause := time.Duration(0)
				if longEvery > 0 && current.Processed%longEvery == 0 {
					pause = 60 * time.Second
				} else if shortEvery > 0 && current.Processed%shortEvery == 0 {
					pause = 2 * time.Second
				}
				if pause > 0 {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(pause):
					}
				}
			}
		}
		if page.Done {
			return nil
		}
		if len(page.Messages) == 0 {
			return errors.New("history page did not advance")
		}
	}
}

// historyPageRetryDelays: waits before asking again for a page whose
// connection died, about two minutes in all.
var historyPageRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 60 * time.Second}

func waitHistoryFlood(ctx context.Context, err error) (bool, error) {
	wait, flood := tgerr.AsFloodWait(err)
	if !flood {
		return false, nil
	}
	if wait <= 0 {
		wait = time.Second
	}
	timer := time.NewTimer(wait + time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return true, ctx.Err()
	case <-timer.C:
		return true, nil
	}
}

func (a *App) initializeHistory(ctx context.Context, id, accountID string, dialog telegram.Dialog) error {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(ctx); err != nil {
		return err
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	current := a.historyJobs[id]
	if current == nil {
		return errors.New("history job missing")
	}
	if current.Cancelled {
		return context.Canceled
	}
	j := *current
	if j.accountID != "" && j.accountID != accountID {
		return errors.New("history account changed while resuming")
	}
	j.accountID = accountID
	var group map[string]any
	for _, g := range configuredGroupList(cfg) {
		if toString(g["id"]) == j.GroupID {
			group = g
			break
		}
	}
	if group == nil {
		if j.initialized {
			return errors.New("history group was removed")
		}
		for _, g := range configuredGroupList(cfg) {
			if toString(g["id"]) == dialog.ID {
				group = g
				j.GroupID = dialog.ID
				break
			}
		}
	}
	added := false
	if group == nil && (chatCompleted(configuredGroupByID(cfg, dialog.ID)) || chatCompleted(configuredGroupByID(cfg, j.GroupID))) {
		return errChatCompleted
	}
	if group == nil {
		group = manualGroup(dialog)
		applyNewChatDefaults(cfg, group)
		groups, _ := cfg["groups"].([]any)
		cfg["groups"] = append(groups, group)
		j.GroupID = dialog.ID
		added = true
	}
	if pin := toString(group["monitorAccount"]); pin != "" && pin != accountID {
		return errors.New("history group is pinned to another account")
	}
	if group["suspended"] == true {
		return errors.New("history group is suspended")
	}
	if chatCompleted(group) {
		return errChatCompleted
	}
	j.Group = toString(group["name"])
	j.query = dialog.ID
	if !j.initialized {
		switch {
		case j.Mode == "pull-older" && (j.OffsetDate > 0 || j.MinDate > 0 || j.cursor > 0):
			// A date window or an explicit start message is walked whole;
			// files already downloaded in it are recognised by the library
			// and not fetched again.
		case j.Mode == "pull-older":
			err = a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(MIN(message_id),0) FROM downloads WHERE group_id=? AND message_id BETWEEN 1 AND 2147483647 AND file_type IS NOT 'stories'`, j.GroupID).Scan(&j.cursor)
		case j.Mode == "catch-up":
			err = a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(MAX(message_id),0) FROM downloads WHERE group_id=? AND message_id BETWEEN 1 AND 2147483647 AND file_type IS NOT 'stories'`, j.GroupID).Scan(&j.minID)
		}
		if err != nil {
			return err
		}
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !j.initialized {
		// Every mode recovers the chat's earlier failed downloads (#147);
		// completed ones are only re-checked by a rescan's walk.
		if j.RequeuedFailed, err = engine.RequeueFailedTx(ctx, tx, j.GroupID); err != nil {
			return err
		}
		j.initialized = true
	}
	if added {
		encoded, e := json.Marshal(cfg)
		if e != nil {
			return e
		}
		_, err = tx.ExecContext(ctx, `UPDATE kv SET value=?,updated_at=? WHERE key='config'`, string(encoded), time.Now().UnixMilli())
		if err != nil {
			return err
		}
	}
	if err = historySaveTx(ctx, tx, j); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	*current = j
	if added {
		a.hub.Broadcast(ws.Event{Type: "config_updated", Flat: true})
	}
	return nil
}

func (a *App) checkpointHistory(ctx context.Context, id string, session *engine.MessageSession, cursor int, message *tg.Message, target engine.Target, allowed bool) error {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(ctx); err != nil {
		return err
	}
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	current := a.historyJobs[id]
	if current == nil {
		return errors.New("history job missing")
	}
	if current.Cancelled {
		return context.Canceled
	}
	if current.Limit != nil && current.Processed >= *current.Limit {
		return nil
	}
	j := *current
	// Most modes walk newest to oldest, so the cursor falls; from-first walks
	// the other way and the cursor rises.
	oldest := j.Mode == historyModeFirst
	if cursor <= 0 || (j.cursor > 0 && ((oldest && cursor <= j.cursor) || (!oldest && cursor >= j.cursor))) {
		return errors.New("history checkpoint did not advance")
	}
	j.cursor = cursor
	j.Processed++
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	directSettings, accountID, scanRoute := scanRouteSettings(cfg, j.GroupID)
	directOnly := scanRoute == "direct"
	forwardLimit := 0
	if scanRoute == "direct" || scanRoute == "both" {
		forwardLimit = a.forwarderConfig(ctx).queueSize
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var workID int64
	var queuedForward bool
	if allowed {
		if target.ID != j.GroupID {
			return errors.New("history filter selected another group")
		}
		if scanRoute == "direct" || scanRoute == "both" {
			queuedForward, err = insertDirectScanTx(ctx, tx, target.ID, target.Name, accountID, directSettings, cfg, forwardLimit, message)
			if err != nil {
				return err
			}
		}
		if !directOnly {
			var changed bool
			repair := j.Mode == "rescan"
			if !repair {
				// A message whose earlier download failed is fetched again
				// by every mode, not only by a rescan.
				if repair, err = engine.FailedTx(ctx, tx, target.ID, int64(message.ID)); err != nil {
					return err
				}
			}
			workID, changed, err = session.QueueTx(ctx, tx, target, message, repair)
			if err != nil {
				return err
			}
			if changed {
				j.Downloaded++
			}
		}
	}
	if err = historySaveTx(ctx, tx, j); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	*current = j
	session.Wake(workID)
	if queuedForward {
		a.notifyForwardQueue()
		select {
		case a.forwards <- struct{}{}:
		default:
		}
	}
	a.hub.Broadcast(ws.Event{Type: "history_progress", Flat: true, Payload: map[string]any{"jobId": j.ID, "processed": j.Processed, "downloaded": j.Downloaded, "skipped": j.Processed - j.Downloaded, "urls": 0, "group": j.Group, "groupId": j.GroupID, "limit": j.Limit, "startedAt": j.StartedAt, "mode": j.Mode, "currentId": cursor}})
	return nil
}

func (a *App) finishHistory(id string, cause error) {
	// Shutdown leaves the durable running row and exact committed cursor for
	// the next process. An explicit cancellation is persisted before its ack.
	if a.ctx.Err() != nil {
		return
	}
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	current := a.historyJobs[id]
	if current == nil {
		return
	}
	j := *current
	now := time.Now().UnixMilli()
	j.FinishedAt = &now
	j.State = "done"
	if j.Cancelled {
		j.State = "cancelled"
	} else if cause != nil {
		j.State = "error"
		s := cause.Error()
		j.Error = &s
	}
	saved, err := a.historySaved(a.ctx)
	cfg, configErr := a.config.Load(a.ctx)
	if err == nil {
		err = configErr
	}
	cutoff := historyCutoff(cfg)
	if err == nil {
		filtered := make([]historyJob, 0, len(saved)+1)
		for _, old := range saved {
			when := old.StartedAt
			if old.FinishedAt != nil {
				when = *old.FinishedAt
			}
			if old.ID != j.ID && when >= cutoff {
				filtered = append(filtered, old)
			}
		}
		filtered = append(filtered, j)
		var data []byte
		data, err = json.Marshal(filtered)
		if err == nil {
			tx, e := a.db.Writer.BeginTx(a.ctx, nil)
			err = e
			if err == nil {
				err = historySaveTx(a.ctx, tx, j)
				if err == nil {
					_, err = tx.ExecContext(a.ctx, `INSERT INTO kv(key,value,updated_at) VALUES('history_jobs',?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, string(data), now)
				}
				if err == nil {
					_, err = tx.ExecContext(a.ctx, `DELETE FROM tgdl_history_jobs WHERE state<>'running' AND json_extract(payload,'$.job.finishedAt')<?`, cutoff)
				}
				if err == nil {
					err = tx.Commit()
				}
				tx.Rollback()
			}
		}
	}
	if err != nil {
		if a.output != nil {
			fmt.Fprintf(a.output, "History completion remains pending: %v\n", err)
		}
		return
	}
	*current = j
	event := "history_done"
	if j.State == "cancelled" {
		event = "history_cancelled"
	}
	if j.State == "error" {
		event = "history_error"
	}
	data, _ := json.Marshal(j)
	payload := map[string]any{}
	_ = json.Unmarshal(data, &payload)
	payload["jobId"] = j.ID
	a.hub.Broadcast(ws.Event{Type: event, Flat: true, Payload: payload})
}

func (a *App) startHistoryDrain(restart bool) {
	a.historyMu.Lock()
	if a.historyDrain {
		a.historyMu.Unlock()
		return
	}
	a.historyDrain = true
	a.historyMu.Unlock()
	if !a.launchMaintenance(func() {
		owned := true
		defer func() {
			if owned {
				a.historyMu.Lock()
				a.historyDrain = false
				a.historyMu.Unlock()
			}
		}()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			if a.ctx.Err() != nil {
				return
			}
			a.monitorOp.Lock()
			// Purge/account changes hold monitorOp while deleting queued work.
			// Read after acquiring it; an older snapshot can reopen accounts
			// after a successful purge has removed the last manual job.
			pending, err := a.monitor.PendingManual(a.ctx)
			if err == nil && pending > 0 && (restart || a.monitor.RequireRunning() != nil) {
				err = a.startTelegramEngine(a.ctx, false)
				restart = false
			}
			if err == nil {
				err = a.monitor.StopIdleJobs(a.ctx)
			}
			a.monitorOp.Unlock()
			if err != nil {
				if a.output != nil {
					fmt.Fprintf(a.output, "History queue drain stopped: %v\n", err)
				}
				return
			}
			a.historyMu.Lock()
			running := len(a.historyCancel)
			// Recheck under the checkpoint mutex: the preceding query can be
			// older than the final enqueue of a just-finished enumerator.
			pending, err = a.monitor.PendingManual(a.ctx)
			if err == nil && pending == 0 && running == 0 {
				a.historyDrain = false
				owned = false
				a.historyMu.Unlock()
				return
			}
			a.historyMu.Unlock()
			if err != nil {
				return
			}
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}) {
		a.historyMu.Lock()
		a.historyDrain = false
		a.historyMu.Unlock()
	}
}
