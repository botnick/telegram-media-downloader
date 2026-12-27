package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/front"
)

func registerUnsentRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/unsent", a.requireAdmin(http.HandlerFunc(a.handleUnsent)))
	mux.Handle("DELETE /api/unsent", a.requireAdmin(http.HandlerFunc(a.handleUnsentDelete)))
	mux.Handle("GET /api/unsent/{id}/file", a.requireAdmin(http.HandlerFunc(a.handleUnsentFile)))
	mux.Handle("GET /api/unsent/settings", a.requireAdmin(http.HandlerFunc(a.handleUnsentSettings)))
	mux.Handle("PUT /api/unsent/settings", a.requireAdmin(http.HandlerFunc(a.handleUnsentSettingsSave)))
}

func (a *App) handleUnsentSettings(w http.ResponseWriter, r *http.Request) {
	var waiting, kept int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*)-COUNT(deleted_at),COUNT(deleted_at) FROM tgdl_unsent`).Scan(&waiting, &kept); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": a.unsent.current(), "waiting": waiting, "kept": kept, "watching": a.monitor.RequireRunning() == nil})
}

func (a *App) handleUnsentSettingsSave(w http.ResponseWriter, r *http.Request) {
	settings := a.unsent.current() // what is not sent stays
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&settings); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if problem := settings.problem(); problem != "" {
		writeJSONError(w, http.StatusBadRequest, problem)
		return
	}
	if err := a.unsent.save(r.Context(), settings); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Could not save")
		return
	}
	a.handleUnsentSettings(w, r)
}

// GET /api/unsent?chat=<id>&q=<words>&before=<cursor>
func (a *App) handleUnsent(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	where, args := `u.deleted_at IS NOT NULL`, []any{}
	if chat := query.Get("chat"); chat != "" {
		// Telegram's own apps leave out the 100 that marks a channel or supergroup.
		full := chat
		if id, err := strconv.ParseInt(chat, 10, 64); err == nil && id < 0 && id > -1000000000000 {
			full = strconv.FormatInt(id-1000000000000, 10)
		}
		where += ` AND u.group_id IN (?,?)`
		args = append(args, chat, full)
	}
	for _, word := range strings.Fields(query.Get("q")) {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(word) + "%"
		where += ` AND (u.text LIKE ? ESCAPE '\' OR u.sender_name LIKE ? ESCAPE '\' OR u.chat_name LIKE ? ESCAPE '\' OR u.before LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like)
	}
	var total int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM tgdl_unsent u WHERE `+where, args...).Scan(&total); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	if at, id, ok := strings.Cut(query.Get("before"), "."); ok {
		stamp, err1 := strconv.ParseInt(at, 10, 64)
		row, err2 := strconv.ParseInt(id, 10, 64)
		if err1 != nil || err2 != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid before")
			return
		}
		where += ` AND (u.deleted_at,u.id)<(?,?)`
		args = append(args, stamp, row)
	}
	const limit = 60
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT u.id,u.group_id,u.message_id,u.kind,COALESCE(u.chat_name,d.group_name,''),COALESCE(u.sender_id,''),COALESCE(u.sender_name,''),u.date,u.deleted_at,u.text,COALESCE(u.before,''),COALESCE(u.entities,''),
			COALESCE(u.media_kind,''),COALESCE(u.media_name,''),u.size,u.seconds,u.file IS NOT NULL,d.id,COALESCE(d.file_path,d.archive_path,'')
		FROM tgdl_unsent u LEFT JOIN downloads d ON d.group_id=u.group_id AND d.message_id=u.message_id WHERE `+where+` ORDER BY u.deleted_at DESC,u.id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	next := ""
	for rows.Next() {
		var id, message, date, deleted, size, seconds int64
		var group, kind, chat, senderID, sender, text, before, entities, media, name, path string
		var kept bool
		var download sql.NullInt64
		if err := rows.Scan(&id, &group, &message, &kind, &chat, &senderID, &sender, &date, &deleted, &text, &before, &entities, &media, &name, &size, &seconds, &kept, &download, &path); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database query failed")
			return
		}
		if len(items) == limit {
			last := items[limit-1]
			next = strconv.FormatInt(last["deletedAt"].(int64), 10) + "." + strconv.FormatInt(last["id"].(int64), 10)
			break
		}
		item := map[string]any{"id": id, "groupId": group, "messageId": message, "kind": kind, "chat": chat, "senderId": senderID, "sender": sender, "date": date * 1000, "deletedAt": deleted, "text": text}
		if before != "" {
			item["before"] = before
		}
		if entities != "" {
			item["entities"] = json.RawMessage(entities)
		}
		if media != "" {
			// file: here, library (with downloadId) or missing.
			file := "missing"
			if kept {
				file = "here"
			} else if download.Valid && path != "" {
				file = "library"
				item["downloadId"] = download.Int64
			}
			item["media"] = map[string]any{"kind": media, "name": name, "size": size, "seconds": seconds, "file": file}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "next": next, "enabled": a.unsent.current().Enabled})
}

func (a *App) handleUnsentDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || !body.All && len(body.IDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Give ids, or all")
		return
	}
	where, args := `deleted_at IS NOT NULL`, []any{}
	if !body.All {
		raw, _ := json.Marshal(body.IDs)
		where += ` AND id IN (SELECT value FROM json_each(?))`
		args = append(args, string(raw))
	}
	deleted := 0
	for {
		n, err := a.unsent.drop(r.Context(), where, args...)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Could not delete")
			return
		}
		if deleted += n; n < 500 {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "deleted": deleted})
}

func (a *App) handleUnsentFile(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	var file, name, kind string
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(file,''),COALESCE(media_name,''),COALESCE(media_kind,'') FROM tgdl_unsent WHERE id=?`, id).Scan(&file, &name, &kind); err != nil || file == "" {
		writeText(w, r, http.StatusNotFound, "File not found")
		return
	}
	f, err := os.Open(filepath.Join(a.unsent.folder(), filepath.Base(file)))
	if err != nil {
		writeText(w, r, http.StatusNotFound, "File not found")
		return
	}
	defer f.Close()
	if name == "" {
		name = file
	}
	disposition := "attachment"
	switch kind {
	case "photo", "video", "audio", "gif", "sticker":
		if ext := strings.ToLower(filepath.Ext(name)); ext != ".svg" && ext != ".html" && ext != ".htm" && !truthy(r.URL.Query().Get("download")) {
			disposition = "inline"
		}
	}
	w.Header().Set("Content-Disposition", disposition+`; filename="`+strings.ReplaceAll(asciiFileName(name), `"`, "_")+`"; filename*=UTF-8''`+encodeFileComponent(name))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = front.ServeContent(w, r, f, name)
}
