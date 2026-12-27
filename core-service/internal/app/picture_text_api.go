package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ocr"
)

func registerPictureTextRoutes(mux *http.ServeMux, a *App) {
	s := a.pictureText
	mux.Handle("GET /api/picture-text", a.requireAdmin(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/picture-text", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/picture-text", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
	mux.Handle("POST /api/picture-text/existing", a.requireAdmin(http.HandlerFunc(s.handleExisting)))
	mux.Handle("GET /api/downloads/{id}/picture-text", a.requireSession(http.HandlerFunc(s.handleText)))
	mux.Handle("POST /api/downloads/{id}/picture-text", a.requireAdmin(http.HandlerFunc(s.handleRead)))
	mux.Handle("DELETE /api/downloads/{id}/picture-text", a.requireAdmin(http.HandlerFunc(s.handleForget)))
}

func (s *pictureTextService) view(ctx context.Context) (map[string]any, error) {
	s.mu.Lock()
	state := s.state
	var current any
	if c := s.current; c != nil {
		current = map[string]any{"id": c.ID, "name": c.Name, "progress": c.Progress}
	}
	download := s.fetch
	retryAt := int64(0)
	if time.Until(s.retryAt) > 0 {
		retryAt = s.retryAt.UnixMilli()
	}
	s.mu.Unlock()
	view := map[string]any{
		"pack": state.Pack, "auto": state.Auto, "photo": state.Photo, "video": state.Video, "existing": state.Existing, "error": state.LastError, "retryAt": retryAt,
		"current": current, "download": download, "ffmpeg": s.ffmpeg() != "",
		"sizes": map[string]int64{ocr.ThaiEnglish: ocr.Size(ocr.ThaiEnglish), ocr.Every: ocr.Size(ocr.Every)},
	}
	var done, empty, failed, queued, photos, videos int64
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='done'),0),COALESCE(SUM(status='done' AND text=''),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='queued'),0) FROM tgdl_picture_texts`).Scan(&done, &empty, &failed, &queued)
	if err != nil {
		return nil, err
	}
	// Everything not read yet: what the button for older files would send.
	err = s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(d.file_type='photo'),0),COALESCE(SUM(d.file_type='video'),0) FROM downloads d LEFT JOIN tgdl_picture_texts t ON t.download_id=d.id
		WHERE (t.download_id IS NULL OR t.status='failed') AND ((d.file_type='photo' AND ?) OR (d.file_type='video' AND ?))
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`, state.Photo, state.Video && s.ffmpeg() != "").Scan(&photos, &videos)
	if err != nil {
		return nil, err
	}
	view["done"], view["withText"], view["failed"], view["queued"], view["leftPhotos"], view["leftVideos"] = done, done-empty, failed, queued, photos, videos
	return view, nil
}

func (s *pictureTextService) writeView(w http.ResponseWriter, r *http.Request) {
	view, err := s.view(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the status of text in pictures is not available")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *pictureTextService) handleGet(w http.ResponseWriter, r *http.Request) { s.writeView(w, r) }

const pictureTextNotSaved = "the settings of text in pictures could not be saved"

// handleSave changes what is in the body. A pack switches the engine on; the
// worker downloads its models.
func (s *pictureTextService) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pack  *string `json:"pack"`
		Auto  *bool   `json:"auto"`
		Photo *bool   `json:"photo"`
		Video *bool   `json:"video"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if body.Pack != nil && ocr.Files(*body.Pack) == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "pack must be all or th-en", "code": "BAD_PACK"})
		return
	}
	newest := int64(0)
	if err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest); err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureTextNotSaved)
		return
	}
	s.mu.Lock()
	if body.Auto != nil && *body.Auto != s.state.Auto {
		s.state.Auto = *body.Auto
		if s.state.Auto != s.state.Existing {
			// Switched on: older files wait for their own button. Switched
			// off during that pass: it still covers what is here now.
			s.state.Since = newest
		}
	}
	for _, field := range []struct{ to, from *bool }{{&s.state.Photo, body.Photo}, {&s.state.Video, body.Video}} {
		if field.from != nil {
			*field.to = *field.from
		}
	}
	if body.Pack != nil && *body.Pack != s.state.Pack {
		s.state.Pack, s.state.LastError = *body.Pack, ""
		s.stopLocked()
	}
	err := s.saveLocked(r.Context())
	s.poke()
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureTextNotSaved)
		return
	}
	s.writeView(w, r)
}

// handleRemove switches the engine off and deletes its models. Texts stay.
func (s *pictureTextService) handleRemove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.state.Pack, s.state.LastError, s.state.Auto, s.state.Existing = "", "", false, false
	s.stopLocked()
	err := s.saveLocked(r.Context())
	s.mu.Unlock()
	if err == nil {
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_picture_texts WHERE status=?`, speechQueued)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureTextNotSaved)
		return
	}
	s.writeView(w, r)
}

// handleExisting starts or stops the pass over the files from before.
func (s *pictureTextService) handleExisting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Run bool `json:"run"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	newest := int64(0)
	err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest)
	if err == nil && body.Run { // files that failed get another chance
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_picture_texts WHERE status=?`, speechFailed)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "reading the older files could not be started")
		return
	}
	s.mu.Lock()
	if body.Run && s.state.Pack == "" {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "text in pictures is switched off", "code": "NOT_CONNECTED"})
		return
	}
	if body.Run != s.state.Existing {
		s.state.Existing = body.Run
		if !s.state.Auto {
			s.state.Since = newest
		}
		s.missing = map[int64]time.Time{}
		if body.Run {
			s.waits, s.retryAt = 0, time.Time{}
			s.poke()
		} else {
			s.stopLocked()
		}
	}
	err = s.saveLocked(r.Context())
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureTextNotSaved)
		return
	}
	s.writeView(w, r)
}

func (s *pictureTextService) writeText(w http.ResponseWriter, r *http.Request, id int64) {
	var status, lines, problem string
	err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT status,lines,error FROM tgdl_picture_texts WHERE download_id=?`, id).Scan(&status, &lines, &problem)
	if errors.Is(err, sql.ErrNoRows) || status == speechRemoved {
		status, lines = "none", "[]"
	} else if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the text could not be read")
		return
	}
	session, _ := auth.SessionFromContext(r.Context())
	admin := session.Role == "admin"
	if !admin && status != speechDone {
		status, problem = "none", ""
	}
	answer := map[string]any{"status": status, "lines": json.RawMessage(lines), "error": problem}
	if admin {
		s.mu.Lock()
		answer["available"] = s.state.Pack != ""
		if s.current != nil && s.current.ID == id {
			answer["status"], answer["progress"] = "running", s.current.Progress
		}
		if status == speechQueued && time.Until(s.retryAt) > 0 {
			answer["error"] = s.state.LastError // why it is not moving
		}
		s.mu.Unlock()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, answer)
}

func (s *pictureTextService) handleText(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		s.writeText(w, r, id)
	}
}

// handleRead puts one file first in line, whatever the settings say about
// its type or age.
func (s *pictureTextService) handleRead(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	on, running := s.state.Pack != "", s.current != nil && s.current.ID == id
	s.mu.Unlock()
	if !on {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "text in pictures is switched off", "code": "NOT_CONNECTED"})
		return
	}
	if !running {
		res, err := s.app.db.Writer.ExecContext(r.Context(), `INSERT INTO tgdl_picture_texts(download_id,status,updated_at) SELECT id,?,? FROM downloads WHERE id=? AND file_type IN ('photo','video','gif','sticker','document')
			ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,updated_at=excluded.updated_at,error=''`, speechQueued, time.Now().UnixMilli(), id)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "the file could not be queued")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeJSONError(w, http.StatusNotFound, "no such picture or video")
			return
		}
		s.mu.Lock()
		s.waits, s.retryAt = 0, time.Time{} // somebody is waiting: try now
		s.mu.Unlock()
		s.poke()
	}
	s.writeText(w, r, id)
}

// handleForget deletes the text of one file, or takes the file out of line.
func (s *pictureTextService) handleForget(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// Only a second try is in line: the text from before stays.
	res, err := s.app.db.Writer.ExecContext(r.Context(), `UPDATE tgdl_picture_texts SET status=? WHERE download_id=? AND status=? AND text<>''`, speechDone, id, speechQueued)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = s.store(r.Context(), id, speechRemoved, "", nil, "")
		}
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the text could not be deleted")
		return
	}
	s.mu.Lock()
	if s.current != nil && s.current.ID == id {
		s.current.cancel()
		s.current = nil
	}
	s.mu.Unlock()
	s.writeText(w, r, id)
}

// pictureTextMatch finds the pictures that show a term: as it is, or, for
// longer ones, written so that a misread mark does not matter. The result is
// a condition on the id of a file.
func pictureTextMatch(id, term string) (string, []any) {
	if utf8.RuneCountInString(term) < 3 {
		return id + ` IN (SELECT download_id FROM tgdl_picture_texts WHERE text LIKE ? ESCAPE '\')`,
			[]any{"%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"}
	}
	match := `text:"` + term + `"`
	if fold := ocr.Fold(term); utf8.RuneCountInString(fold) >= 4 {
		match += ` OR folded:"` + fold + `"`
	}
	return id + ` IN (SELECT rowid FROM tgdl_picture_texts_fts WHERE tgdl_picture_texts_fts MATCH ?)`, []any{match}
}
