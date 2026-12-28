package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
//
// Reading a conversation moves a second mark (#159): messages up to and
// including one of them, as far as they were here at that time. An item is
// new when it is past the cursors and not covered by that mark.
func registerUnseenRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/chats/unseen", admin(a.handleUnseenCounts))
	mux.Handle("POST /api/chats/seen-all", admin(a.handleSeenAll))
	mux.Handle("POST /api/chats/{id}/seen", admin(a.handleChatSeen))
	mux.Handle("POST /api/chats/{id}/unseen", admin(a.handleChatUnseen))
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

// readingOrder puts message ids in the order they were written: those an
// export brings from before a group became a supergroup are numbered from
// exportOldID on, and come first.
func readingOrder(column string) string {
	return `(` + column + `-(` + column + `>=2000000000)*4000000000)`
}

func readingPlace(messageID int64) int64 {
	if messageID >= exportOldID {
		return messageID - 2*exportOldID
	}
	return messageID
}

// What the mark s covers; stories are not part of a conversation.
var (
	unseenMessageNew = `m.deleted_at IS NULL AND m.service IS NULL
		AND NOT (s.read_message IS NOT NULL AND ` + readingOrder("m.message_id") + `<=s.read_message AND m.archived_at<=s.read_at)
		AND NOT EXISTS (SELECT 1 FROM downloads d WHERE d.group_id=m.group_id AND d.message_id=m.message_id AND ` + unseenFilePresent + `)`
	unseenFileNew = unseenFilePresent + `
		AND NOT (s.read_message IS NOT NULL AND ` + readingOrder("d.message_id") + `<=s.read_message AND d.id<=s.read_media AND COALESCE(d.file_type,'')<>'stories')`
)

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
		WHERE d.id>? AND d.id>COALESCE(s.media_seen_id, ?) AND `+unseenFileNew+`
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
		WHERE m.archived_at>? AND m.archived_at>COALESCE(s.messages_seen_at, ?) AND `+unseenMessageNew+`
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

// chatSeen is how far one chat was looked at.
type chatSeen struct {
	unseenCursor
	message sql.NullInt64 // the mark in the conversation, see readingOrder
	upTo    unseenCursor  // what was here when it was set
}

func readChatSeen(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, groupID string) (s chatSeen, err error) {
	err = q.QueryRowContext(ctx, `SELECT media_seen_id,messages_seen_at,read_message,COALESCE(read_media,0),COALESCE(read_at,0) FROM tgdl_chat_seen
		WHERE group_id IN (?,'') ORDER BY group_id DESC LIMIT 1`, groupID).Scan(&s.Media, &s.Messages, &s.message, &s.upTo.Media, &s.upTo.Messages)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

// firstUnseen is the oldest saved message of a chat that is new, or whose
// file is; 0 when there is none.
func (a *App) firstUnseen(ctx context.Context, groupID string) (int, error) {
	seen, err := readChatSeen(ctx, a.db.Reader, groupID)
	if err != nil {
		return 0, err
	}
	// The unary plus keeps to the index of what arrived last: most of a chat
	// was seen long ago.
	var id int
	err = a.db.Reader.QueryRowContext(ctx, `SELECT message_id FROM (
		SELECT m.date, m.message_id FROM tgdl_chat_messages m LEFT JOIN tgdl_chat_seen s ON s.group_id=m.group_id
			WHERE +m.group_id=? AND m.archived_at>? AND `+unseenMessageNew+`
		UNION ALL
		SELECT m.date, m.message_id FROM downloads d JOIN tgdl_chat_messages m ON m.group_id=d.group_id AND m.message_id=d.message_id LEFT JOIN tgdl_chat_seen s ON s.group_id=d.group_id
			WHERE CAST(d.group_id AS TEXT)=? AND d.id>? AND `+unseenFileNew+`
		) ORDER BY date, message_id LIMIT 1`, groupID, seen.Messages, groupID, seen.Media).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// markRead moves the mark of a chat to a message: it and everything written
// before it is seen, as far as it was here at upTo.
func (a *App) markRead(ctx context.Context, groupID string, messageID int64, upTo unseenCursor) error {
	place := readingPlace(messageID)
	return a.changeSeen(ctx, groupID, func(tx *sql.Tx, seen chatSeen, now unseenCursor) (chatSeen, error) {
		if upTo.Media <= 0 || upTo.Media > now.Media {
			upTo.Media = now.Media
		}
		if upTo.Messages <= 0 || upTo.Messages > now.Messages {
			upTo.Messages = now.Messages
		}
		if seen.message.Valid && place < seen.message.Int64 {
			// Older messages came in later, from a history backfill or an
			// import. When all that was here before them is read, the
			// cursors can say so, and the mark is free to go back.
			var left bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tgdl_chat_messages m LEFT JOIN tgdl_chat_seen s ON s.group_id=m.group_id
					WHERE +m.group_id=? AND m.archived_at>? AND m.archived_at<=? AND `+unseenMessageNew+`)
				OR EXISTS(SELECT 1 FROM downloads d LEFT JOIN tgdl_chat_seen s ON s.group_id=d.group_id
					WHERE CAST(d.group_id AS TEXT)=? AND d.id>? AND d.id<=? AND `+unseenFileNew+`)`,
				groupID, seen.Messages, seen.upTo.Messages, groupID, seen.Media, seen.upTo.Media).Scan(&left); err != nil || left {
				return seen, err
			}
			seen.Messages, seen.Media = max(seen.Messages, seen.upTo.Messages), max(seen.Media, seen.upTo.Media)
			seen.upTo = unseenCursor{}
		}
		seen.message = sql.NullInt64{Int64: place, Valid: true}
		seen.upTo.Messages, seen.upTo.Media = max(seen.upTo.Messages, upTo.Messages), max(seen.upTo.Media, upTo.Media)
		return seen, nil
	})
}

// markUnread makes a message and everything after it new again; 0 is the
// last message of the chat. False when the chat has none.
func (a *App) markUnread(ctx context.Context, groupID string, messageID int64) (found bool, err error) {
	err = a.changeSeen(ctx, groupID, func(tx *sql.Tx, seen chatSeen, now unseenCursor) (chatSeen, error) {
		const visible = `m.deleted_at IS NULL AND m.service IS NULL`
		place := readingPlace(messageID)
		if messageID <= 0 {
			var last sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT MAX(place) FROM (SELECT MAX(`+readingOrder("m.message_id")+`) place FROM tgdl_chat_messages m WHERE m.group_id=? AND `+visible+`
				UNION ALL SELECT MAX(`+readingOrder("d.message_id")+`) FROM downloads d WHERE d.group_id=? AND COALESCE(d.file_type,'')<>'stories' AND `+unseenFilePresent+`)`, groupID, groupID).Scan(&last); err != nil || !last.Valid {
				return seen, err
			}
			place = last.Int64
		}
		// The cursors go back to just before the first of them arrived; the
		// mark covers what else came since.
		var messages, media sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT MIN(m.archived_at) FROM tgdl_chat_messages m WHERE m.group_id=? AND `+readingOrder("m.message_id")+`>=? AND `+visible+`),
			(SELECT MIN(d.id) FROM downloads d WHERE d.group_id=? AND `+readingOrder("d.message_id")+`>=? AND COALESCE(d.file_type,'')<>'stories' AND `+unseenFilePresent+`)`,
			groupID, place, groupID, place).Scan(&messages, &media); err != nil {
			return seen, err
		}
		if !messages.Valid && !media.Valid {
			return seen, nil
		}
		found = true
		if messages.Valid {
			seen.Messages = min(seen.Messages, messages.Int64-1)
		}
		if media.Valid {
			seen.Media = min(seen.Media, media.Int64-1)
		}
		seen.message, seen.upTo = sql.NullInt64{Int64: place - 1, Valid: true}, now
		return seen, nil
	})
	return found, err
}

// changeSeen replaces what is known about one chat in one step.
func (a *App) changeSeen(ctx context.Context, groupID string, change func(tx *sql.Tx, seen chatSeen, now unseenCursor) (chatSeen, error)) error {
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now, err := a.currentUnseenCursor(ctx, tx)
	if err != nil {
		return err
	}
	before, err := readChatSeen(ctx, tx, groupID)
	if err != nil {
		return err
	}
	seen, err := change(tx, before, now)
	if err != nil || seen == before {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tgdl_chat_seen(group_id,media_seen_id,messages_seen_at,read_message,read_media,read_at,updated_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(group_id) DO UPDATE SET media_seen_id=excluded.media_seen_id, messages_seen_at=excluded.messages_seen_at, read_message=excluded.read_message,
			read_media=excluded.read_media, read_at=excluded.read_at, updated_at=excluded.updated_at`,
		groupID, seen.Media, seen.Messages, seen.message, seen.upTo.Media, seen.upTo.Messages, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if a.hub != nil {
		a.hub.Broadcast(ws.Event{Type: "unseen_changed", Payload: map[string]any{"groupId": groupID, "scope": "all"}, Roles: []string{"admin"}})
	}
	return nil
}

type seenRequest struct {
	Scope   string       `json:"scope"`
	UpTo    unseenCursor `json:"upTo"`
	Message int64        `json:"message"` // only this one and what was written before it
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
	mark := func() error { return a.markSeen(r.Context(), id, req.Scope, req.UpTo) }
	if req.Message > 0 {
		mark = func() error { return a.markRead(r.Context(), id, req.Message, req.UpTo) }
	}
	if err := mark(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "mark seen failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "groupId": id, "scope": req.Scope})
}

// handleChatUnseen marks a chat as new from a message on, or its last one.
func (a *App) handleChatUnseen(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 128 {
		writeJSONError(w, http.StatusBadRequest, "invalid chat id")
		return
	}
	req, ok := decodeSeenRequest(w, r)
	if !ok {
		return
	}
	found, err := a.markUnread(r.Context(), id, req.Message)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "mark unseen failed")
		return
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "nothing here to mark")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "groupId": id})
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
