package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Unseen badges (#148). The dashboard remembers, per chat, how far it has
// looked at downloaded files (a downloads.id cursor) and at archived
// messages (an archived_at cursor). Anything past a cursor is "new". This
// is dashboard state only: nothing is ever marked read in Telegram.
//
// Counting rules:
//   - photos: photo, image, sticker; videos: video; audio: audio (voice
//     included); files: every other type (documents, stories, ...).
//     Only rows whose file is on disk or archived count, like the sidebar.
//   - messages: archived, not deleted, not service messages that have no
//     downloaded file. A message whose file was downloaded is counted once,
//     by its file, so total = messages + photos + videos + audio + files.
func registerUnseenRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/chats/unseen", admin(a.handleUnseenCounts))
	mux.Handle("POST /api/chats/seen-all", admin(a.handleSeenAll))
	mux.Handle("POST /api/chats/{id}/seen", admin(a.handleChatSeen))
}

type unseenCounts struct {
	Messages int64 `json:"messages"`
	Photos   int64 `json:"photos"`
	Videos   int64 `json:"videos"`
	Audio    int64 `json:"audio"`
	Files    int64 `json:"files"`
	Total    int64 `json:"total"`
}

// unseenCursor is the end of the library right now: marking seen "up to
// here" never hides something that arrives after the page was drawn.
type unseenCursor struct {
	Media    int64 `json:"media"`
	Messages int64 `json:"messages"`
}

const unseenFilePresent = `((d.file_path IS NOT NULL AND d.file_path<>'') OR d.archive_location IS NOT NULL)`

func unseenBucket(fileType string) string {
	switch strings.ToLower(fileType) {
	case "photo", "image", "sticker":
		return "photos"
	case "video":
		return "videos"
	case "audio", "voice":
		return "audio"
	default:
		return "files"
	}
}

func (a *App) currentUnseenCursor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (unseenCursor, error) {
	var c unseenCursor
	err := q.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(id),0) FROM downloads),
		MAX((SELECT COALESCE(MAX(archived_at),0) FROM tgdl_chat_messages), ?)`, time.Now().UnixMilli()).Scan(&c.Media, &c.Messages)
	return c, err
}

// unseenCountsByGroup returns only chats with something new.
func (a *App) unseenCountsByGroup(ctx context.Context) (map[string]*unseenCounts, unseenCursor, error) {
	out := map[string]*unseenCounts{}
	tx, err := a.db.Reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, unseenCursor{}, err
	}
	defer tx.Rollback()
	cursor, err := a.currentUnseenCursor(ctx, tx)
	if err != nil {
		return nil, cursor, err
	}
	var baseMedia, baseMessages, minMedia, minMessages int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT media_seen_id FROM tgdl_chat_seen WHERE group_id=''),0),
		COALESCE((SELECT messages_seen_at FROM tgdl_chat_seen WHERE group_id=''),0),
		COALESCE((SELECT MIN(media_seen_id) FROM tgdl_chat_seen),0),
		COALESCE((SELECT MIN(messages_seen_at) FROM tgdl_chat_seen),0)`).Scan(&baseMedia, &baseMessages, &minMedia, &minMessages); err != nil {
		return nil, cursor, err
	}
	entry := func(id string) *unseenCounts {
		if c := out[id]; c != nil {
			return c
		}
		c := &unseenCounts{}
		out[id] = c
		return c
	}
	// The outer bound (the oldest cursor) turns both scans into range
	// reads of the primary key / archived_at index instead of full scans.
	rows, err := tx.QueryContext(ctx, `SELECT CAST(d.group_id AS TEXT), COALESCE(d.file_type,''), COUNT(*) FROM downloads d
		LEFT JOIN tgdl_chat_seen s ON s.group_id=d.group_id
		WHERE d.id>? AND d.id>COALESCE(s.media_seen_id, ?) AND `+unseenFilePresent+`
		GROUP BY d.group_id, d.file_type`, minMedia, baseMedia)
	if err != nil {
		return nil, cursor, err
	}
	for rows.Next() {
		var id, kind string
		var n int64
		if err := rows.Scan(&id, &kind, &n); err != nil {
			rows.Close()
			return nil, cursor, err
		}
		c := entry(id)
		switch unseenBucket(kind) {
		case "photos":
			c.Photos += n
		case "videos":
			c.Videos += n
		case "audio":
			c.Audio += n
		default:
			c.Files += n
		}
	}
	if err := rows.Close(); err != nil {
		return nil, cursor, err
	}
	if err := rows.Err(); err != nil {
		return nil, cursor, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT m.group_id, COUNT(*) FROM tgdl_chat_messages m
		LEFT JOIN tgdl_chat_seen s ON s.group_id=m.group_id
		WHERE m.archived_at>? AND m.archived_at>COALESCE(s.messages_seen_at, ?) AND m.deleted_at IS NULL AND m.service IS NULL
			AND NOT EXISTS (SELECT 1 FROM downloads d WHERE d.group_id=m.group_id AND d.message_id=m.message_id AND `+unseenFilePresent+`)
		GROUP BY m.group_id`, minMessages, baseMessages)
	if err != nil {
		return nil, cursor, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, cursor, err
		}
		entry(id).Messages += n
	}
	if err := rows.Err(); err != nil {
		return nil, cursor, err
	}
	for _, c := range out {
		c.Total = c.Messages + c.Photos + c.Videos + c.Audio + c.Files
	}
	return out, cursor, nil
}

func (a *App) handleUnseenCounts(w http.ResponseWriter, r *http.Request) {
	groups, cursor, err := a.unseenCountsByGroup(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "unseen count failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "cursor": cursor})
}

// markSeen moves the cursors of one chat ("" = every chat, the baseline
// included) forward to upTo. Cursors never move back.
func (a *App) markSeen(ctx context.Context, groupID, scope string, upTo unseenCursor) error {
	media, messages := scope == "media" || scope == "all", scope == "messages" || scope == "all"
	now := time.Now().UnixMilli()
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := a.currentUnseenCursor(ctx, tx)
	if err != nil {
		return err
	}
	// A client cursor may only narrow "seen" to what it was shown.
	if upTo.Media <= 0 || upTo.Media > current.Media {
		upTo.Media = current.Media
	}
	if upTo.Messages <= 0 || upTo.Messages > current.Messages {
		upTo.Messages = current.Messages
	}
	mediaArg, messagesArg := int64(0), int64(0)
	if media {
		mediaArg = upTo.Media
	}
	if messages {
		messagesArg = upTo.Messages
	}
	if groupID == "" {
		if _, err := tx.ExecContext(ctx, `UPDATE tgdl_chat_seen SET media_seen_id=MAX(media_seen_id,?), messages_seen_at=MAX(messages_seen_at,?), updated_at=?`, mediaArg, messagesArg, now); err != nil {
			return err
		}
	} else {
		// A chat seen for the first time starts from the baseline, so marking
		// one scope does not reveal the other's old content.
		if _, err := tx.ExecContext(ctx, `INSERT INTO tgdl_chat_seen(group_id,media_seen_id,messages_seen_at,updated_at)
			SELECT ?, MAX(COALESCE((SELECT media_seen_id FROM tgdl_chat_seen WHERE group_id=''),0),?), MAX(COALESCE((SELECT messages_seen_at FROM tgdl_chat_seen WHERE group_id=''),0),?), ?
			ON CONFLICT(group_id) DO UPDATE SET media_seen_id=MAX(media_seen_id,excluded.media_seen_id), messages_seen_at=MAX(messages_seen_at,excluded.messages_seen_at), updated_at=excluded.updated_at`,
			groupID, mediaArg, messagesArg, now); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if a.hub != nil {
		a.hub.Broadcast(ws.Event{Type: "unseen_changed", Payload: map[string]any{"groupId": groupID, "scope": scope}, Roles: []string{"admin"}})
	}
	return nil
}

type seenRequest struct {
	Scope string       `json:"scope"`
	UpTo  unseenCursor `json:"upTo"`
}

func decodeSeenRequest(w http.ResponseWriter, r *http.Request) (seenRequest, bool) {
	var req seenRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return req, false
		}
	}
	if req.Scope == "" {
		req.Scope = "all"
	}
	if req.Scope != "all" && req.Scope != "media" && req.Scope != "messages" {
		writeJSONError(w, http.StatusBadRequest, "scope must be media, messages or all")
		return req, false
	}
	return req, true
}

func (a *App) handleChatSeen(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 128 {
		writeJSONError(w, http.StatusBadRequest, "invalid chat id")
		return
	}
	req, ok := decodeSeenRequest(w, r)
	if !ok {
		return
	}
	if err := a.markSeen(r.Context(), id, req.Scope, req.UpTo); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "mark seen failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "groupId": id, "scope": req.Scope})
}

func (a *App) handleSeenAll(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeSeenRequest(w, r)
	if !ok {
		return
	}
	if err := a.markSeen(r.Context(), "", req.Scope, req.UpTo); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "mark seen failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "scope": req.Scope})
}

// notifyUnseen tells open dashboards that new content arrived, at most once
// a second (archive pages and downloads arrive in bursts).
func (a *App) notifyUnseen() {
	if a.hub == nil || !a.unseenNotifyPending.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(time.Second, func() {
		a.unseenNotifyPending.Store(false)
		a.hub.Broadcast(ws.Event{Type: "unseen_changed", Payload: map[string]any{"reason": "new"}, Roles: []string{"admin"}})
	})
}
