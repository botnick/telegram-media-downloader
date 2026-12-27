package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Where the admin stopped in a video or a long recording, shared by every
// browser. Guests share one password, so their positions stay in the browser.

// What Continue watching offers: long enough to come back to, and started for
// real. Shorter files still open where they were left.
const watchListed = "hidden=0 AND done=0 AND duration_ms>=300000 AND position_ms>=30000"

func registerWatchRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/watch", a.requireAdmin(http.HandlerFunc(a.handleWatchList)))
	mux.Handle("GET /api/watch/{id}", a.requireAdmin(http.HandlerFunc(a.handleWatchGet)))
	mux.Handle("PUT /api/watch/{id}", a.requireAdmin(http.HandlerFunc(a.handleWatchPut)))
	mux.Handle("DELETE /api/watch/{id}", a.requireAdmin(http.HandlerFunc(a.handleWatchHide)))
}

// watchDone reports whether only the end credits are left.
func watchDone(position, duration int64) bool {
	return duration > 0 && duration-position <= min(duration/20, 180_000)
}

func (a *App) handleWatchList(w http.ResponseWriter, r *http.Request) {
	_, limit := galleryPageLimit(r.URL.Query(), 50, false)
	files, total, err := a.queryGalleryFiles(r, galleryQuery{watching: true, limit: limit})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database watch query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "total": total})
}

func (a *App) handleWatchGet(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	var position, duration int64
	var done bool
	err := a.db.Reader.QueryRowContext(r.Context(), `SELECT position_ms,duration_ms,done FROM tgdl_watch WHERE download_id=?`, id).Scan(&position, &duration, &done)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusOK, map[string]any{"known": false})
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database watch query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"known": true, "position": float64(position) / 1000, "duration": float64(duration) / 1000, "done": done})
}

func (a *App) handleWatchPut(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	seconds, ok1 := body["position"].(float64)
	length, ok2 := body["duration"].(float64)
	// A year is far past any file and keeps the milliseconds in range.
	if !ok1 || !ok2 || seconds < 0 || length <= 0 || length > 31_536_000 || seconds > length+1 {
		writeJSONError(w, http.StatusBadRequest, "Body must include `position` and `duration` in seconds")
		return
	}
	position, duration := int64(seconds*1000), int64(length*1000)
	done := watchDone(position, duration)
	if done {
		position = 0
	}
	result, err := a.db.Writer.ExecContext(r.Context(), `INSERT INTO tgdl_watch(download_id,position_ms,duration_ms,done,updated_at)
		SELECT id,?,?,?,? FROM downloads WHERE id=?
		ON CONFLICT(download_id) DO UPDATE SET position_ms=excluded.position_ms, duration_ms=excluded.duration_ms, done=excluded.done, hidden=0, updated_at=excluded.updated_at`,
		position, duration, boolInt(done), time.Now().UnixMilli(), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Update failed")
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "done": done})
}

// handleWatchHide takes a file off Continue watching. It still opens where it
// was left, and playing it again brings it back.
func (a *App) handleWatchHide(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	if _, err := a.db.Writer.ExecContext(r.Context(), `UPDATE tgdl_watch SET hidden=1 WHERE download_id=?`, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func watchID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return 0, false
	}
	return id, true
}

// describeWatched adds how far each file was played, 0 to 1.
func describeWatched(ctx context.Context, tx *sql.Tx, items []map[string]any) error {
	byID := map[int64]map[string]any{}
	var ids []int64
	for _, item := range items {
		if kind := item["type"]; item["peer_id"] == "self" && (kind == "videos" || kind == "audio") {
			id := item["id"].(int64)
			byID[id] = item
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	list, _ := json.Marshal(ids)
	rows, err := tx.QueryContext(ctx, `SELECT download_id,position_ms,duration_ms,done FROM tgdl_watch WHERE download_id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, position, duration int64
		var done bool
		if err := rows.Scan(&id, &position, &duration, &done); err != nil {
			return err
		}
		if done {
			byID[id]["watched"] = 1.0
		} else if duration > 0 && position > 0 {
			byID[id]["watched"] = float64(position) / float64(duration)
			byID[id]["watchLeft"] = float64(duration-position) / 1000
		}
	}
	return rows.Err()
}

func watchingWhere() string {
	return " AND d.id IN (SELECT download_id FROM tgdl_watch WHERE " + watchListed + ")"
}

const watchingOrder = "(SELECT updated_at FROM tgdl_watch WHERE download_id=d.id) DESC, d.id DESC"
