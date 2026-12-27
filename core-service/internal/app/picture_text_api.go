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
	view, err := s.progressView(ctx)
	if err != nil {
		return nil, err
	}
	var found int64
	err = s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM tgdl_picture_texts WHERE status='done' AND text<>''`).Scan(&found)
	view["withText"] = found
	return view, err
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
