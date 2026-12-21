package app

import (
	"context"
	"errors"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// A chat marked "Backup completed" (#156) downloads nothing more until it is
// turned off again: no monitoring, no backfill, no pasted links, no retries.
// Its files, catalog and history stay as they are.

const chatCompletedCode = "CHAT_COMPLETED"

var errChatCompleted = errors.New("This chat is marked Backup completed, so nothing more is downloaded from it. Turn that off in the chat's settings to download from it again.")

func chatCompleted(group map[string]any) bool {
	return group != nil && group["completed"] == true
}

// configuredGroupByID returns the chat's entry in config, or nil. A marked
// -100… id also finds an entry saved under the older unsigned id.
func configuredGroupByID(cfg map[string]any, id string) map[string]any {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	return urlGroup(cfg, id)
}

// completedGroupIDs lists the config ids of the chats marked completed.
func completedGroupIDs(cfg map[string]any) []string {
	var ids []string
	for _, group := range configuredGroupList(cfg) {
		if chatCompleted(group) {
			ids = append(ids, toString(group["id"]))
		}
	}
	return ids
}

// queueKeyGroup is the chat of a queue key "<groupId>_<messageId>".
func queueKeyGroup(key string) string {
	if i := strings.LastIndex(key, "_"); i > 0 {
		return key[:i]
	}
	return ""
}

// queueKeyCompleted reports whether a queue key belongs to a completed chat.
func (a *App) queueKeyCompleted(ctx context.Context, key string) (bool, error) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return false, err
	}
	return chatCompleted(configuredGroupByID(cfg, queueKeyGroup(key))), nil
}

// stopChatDownloads cancels a chat's running backfills and its waiting or
// running downloads. It returns how many of each were stopped.
func (a *App) stopChatDownloads(ctx context.Context, groupID string) (backfills, downloads int, err error) {
	a.historyMu.Lock()
	for _, j := range a.historyJobs {
		if !historySameChat(j.GroupID, groupID) || j.State != "running" || j.Cancelled {
			continue
		}
		copy := *j
		copy.Cancelled = true
		data, encodeErr := historyBytes(copy)
		if encodeErr == nil {
			_, encodeErr = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_history_jobs SET payload=? WHERE id=?`, string(data), j.ID)
		}
		if encodeErr != nil {
			err = encodeErr
			continue
		}
		*j = copy
		if cancel := a.historyCancel[j.ID]; cancel != nil {
			cancel()
		}
		backfills++
		a.hub.Broadcast(ws.Event{Type: "history_cancelling", Flat: true, Payload: map[string]any{"jobId": j.ID, "group": j.Group}})
	}
	a.historyMu.Unlock()
	if a.monitor == nil {
		return backfills, 0, err
	}
	n, cancelErr := a.monitor.CancelGroup(ctx, groupID, "chat marked Backup completed")
	if cancelErr != nil && err == nil {
		err = cancelErr
	}
	if n > 0 {
		queueChanged(a, map[string]any{"op": "cancel-chat", "groupId": groupID, "cancelled": n})
	}
	return backfills, n, err
}

// keepCompletedChatsOff keeps monitoring off for completed chats when a whole
// config is saved, e.g. from a dashboard tab that loaded it earlier.
func keepCompletedChatsOff(cfg map[string]any) {
	for _, group := range configuredGroupList(cfg) {
		if chatCompleted(group) {
			group["enabled"] = false
		}
	}
}

// dropCompletedFlags removes "completed" from a whole-config save: it is set
// with PUT /api/groups/{id}, which also stops the chat's work, and a tab
// that loaded the config earlier must not switch it back on or off.
func dropCompletedFlags(patch map[string]any) {
	groups, _ := patch["groups"].([]any)
	for _, raw := range groups {
		if group, ok := raw.(map[string]any); ok {
			delete(group, "completed")
			delete(group, "completedAt")
		}
	}
}
