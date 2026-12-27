package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/botnick/telegram-media-downloader/core-service/internal/front"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

func registerTrashRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/trash", a.requireAdmin(http.HandlerFunc(a.handleTrash)))
	mux.Handle("GET /api/trash/{id}/thumb", a.requireAdmin(http.HandlerFunc(a.handleTrashThumb)))
	mux.Handle("GET /api/trash/{id}/file", a.requireAdmin(http.HandlerFunc(a.handleTrashFile)))
	mux.Handle("POST /api/trash/restore", a.requireAdmin(http.HandlerFunc(a.handleTrashRestore)))
	mux.Handle("POST /api/trash/delete", a.requireAdmin(http.HandlerFunc(a.handleTrashDelete)))
}

// trashChanged tells open dashboards to read the trash again.
func (a *App) trashChanged() {
	a.hub.Broadcast(ws.Event{Type: "trash_changed", Flat: true, Payload: map[string]any{}, Roles: []string{"admin"}})
}

func (a *App) handleTrash(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	fail := func() { writeJSONError(w, http.StatusInternalServerError, "database trash query failed") }
	var count int64
	var oldest int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*),COALESCE(MIN(deleted_at),0) FROM tgdl_trash`).Scan(&count, &oldest); err != nil {
		fail()
		return
	}
	bytes, err := a.trashBytes(r.Context())
	if err != nil {
		fail()
		return
	}
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT id,COALESCE(file_name,''),COALESCE(file_type,''),COALESCE(file_size,0),group_id,COALESCE(group_name,''),deleted_at
		FROM tgdl_trash ORDER BY deleted_at DESC,id DESC LIMIT ? OFFSET ?`, limit, max(0, offset))
	if err != nil {
		fail()
		return
	}
	defer rows.Close()
	files := []map[string]any{}
	for rows.Next() {
		var id, size, deleted int64
		var name, kind, group, groupName string
		if err := rows.Scan(&id, &name, &kind, &size, &group, &groupName, &deleted); err != nil {
			fail()
			return
		}
		files = append(files, map[string]any{"id": id, "name": name, "type": kind, "size": size, "groupId": group, "groupName": groupName, "deletedAt": deleted})
	}
	if err := rows.Err(); err != nil {
		fail()
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": a.trashDays(r.Context()), "count": count, "bytes": bytes, "oldest": oldest, "files": files})
}

func (a *App) trashed(w http.ResponseWriter, r *http.Request) (id int64, stored, kind, name string, ok bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		err = a.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(stored,''),COALESCE(file_type,''),COALESCE(file_name,'') FROM tgdl_trash WHERE id=?`, id).Scan(&stored, &kind, &name)
	}
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSONError(w, http.StatusNotFound, "Not in the trash")
		return 0, "", "", "", false
	}
	return id, stored, kind, name, true
}

func (a *App) handleTrashThumb(w http.ResponseWriter, r *http.Request) {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if id, stored, kind, _, ok := a.trashed(w, r); ok {
		a.serveThumb(w, r, id, a.downloadsDir, stored, kind)
	}
}

func (a *App) handleTrashFile(w http.ResponseWriter, r *http.Request) {
	_, stored, _, name, ok := a.trashed(w, r)
	if !ok {
		return
	}
	f, err := openMedia(a.downloadsDir, stored)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSONError(w, http.StatusNotFound, "File not found")
		return
	}
	defer f.Close()
	if name == "" {
		name = filepath.Base(filepath.FromSlash(stored))
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Disposition", `inline; filename="`+asciiFileName(name)+`"; filename*=UTF-8''`+encodeFileComponent(name))
	_, _ = front.ServeContent(w, r, f, filepath.Base(filepath.FromSlash(stored)))
}

// trashWhere reads which entries are meant: ids, a batch (one deletion), or
// all of them.
func trashWhere(w http.ResponseWriter, r *http.Request) (where, arg string, ok bool) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return "", "", false
	}
	if batch, _ := body["batch"].(string); batch != "" {
		return `batch=?`, batch, true
	}
	if all, _ := body["all"].(bool); all {
		return `?=''`, "", true
	}
	ids, ok := albumIDs(w, body, false)
	return `id IN (SELECT value FROM json_each(?))`, ids, ok
}

// Both calls work in parts, so that no request takes minutes: the caller asks
// again with the returned cursor until it is 0.
func (a *App) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	where, arg, ok := trashWhere(w, r)
	if !ok {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	var list string
	err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(json_group_array(id),'[]') FROM (SELECT id FROM tgdl_trash WHERE `+where+` AND id>? ORDER BY id LIMIT ?)`, arg, after, trashChunk).Scan(&list)
	var ids []int64
	if err == nil {
		err = json.Unmarshal([]byte(list), &ids)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database trash query failed")
		return
	}
	result, err := a.restoreTrash(r.Context(), ids)
	if result.Restored > 0 {
		a.hub.Broadcast(ws.Event{Type: "bulk_delete", Flat: true, Payload: map[string]any{"count": 0, "restored": result.Restored}})
		a.broadcastStatsUpdate(r.Context())
		a.trashChanged()
	}
	if err != nil {
		if errors.Is(err, errPurgePending) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		a.logf("trash restore: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "restore failed")
		return
	}
	next := int64(0)
	if len(ids) == trashChunk {
		next = ids[len(ids)-1]
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "restored": result.Restored, "missing": result.Missing, "blocked": result.Blocked, "next": next})
}

func (a *App) handleTrashDelete(w http.ResponseWriter, r *http.Request) {
	where, arg, ok := trashWhere(w, r)
	if !ok {
		return
	}
	n, err := a.emptyTrash(r.Context(), trashChunk, where, arg)
	if n > 0 {
		a.trashChanged()
	}
	if err != nil {
		a.logf("trash delete: %v", err)
		if n == 0 {
			writeJSONError(w, http.StatusInternalServerError, "delete failed")
			return
		}
	}
	next := 0
	if n == trashChunk {
		next = 1
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "deleted": n, "next": next})
}
