package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speech"
)

func registerSpeechRoutes(mux *http.ServeMux, a *App) {
	s := a.speech
	mux.Handle("GET /api/speech", a.requireAdmin(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/speech", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/speech", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
	mux.Handle("PUT /api/speech/local", a.requireAdmin(http.HandlerFunc(s.handleLocal)))
	mux.Handle("PUT /api/speech/engine", a.requireAdmin(http.HandlerFunc(s.handleEngine)))
	mux.Handle("POST /api/speech/existing", a.requireAdmin(http.HandlerFunc(s.handleExisting)))
	mux.Handle("GET /api/downloads/{id}/transcript", a.requireSession(http.HandlerFunc(s.handleTranscript)))
	mux.Handle("POST /api/downloads/{id}/transcript", a.requireAdmin(http.HandlerFunc(s.handleTranscribe)))
	mux.Handle("DELETE /api/downloads/{id}/transcript", a.requireAdmin(http.HandlerFunc(s.handleForget)))
}

var speechLanguage = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z]{2,4})?$`)

// view is what the dashboard sees; the key never leaves the server.
func (s *speechService) view(ctx context.Context) (map[string]any, error) {
	s.mu.Lock()
	state := s.state
	var current any
	if s.current != nil {
		current = map[string]any{"id": s.current.ID, "name": s.current.Name, "progress": s.current.Progress}
	}
	download := s.fetch
	retryAt := int64(0)
	if time.Until(s.retryAt) > 0 {
		retryAt = s.retryAt.UnixMilli()
	}
	s.mu.Unlock()
	view := map[string]any{
		"connected": state.connected(), "url": state.URL, "hasKey": state.Key != "", "model": state.Model, "language": state.Language, "timed": !state.Plain,
		"auto": state.Auto, "audio": state.Audio, "video": state.Video, "maxMinutes": state.MaxMinutes, "existing": state.Existing,
		"local": state.Local, "download": download, "sizes": map[string]int64{speech.ThaiEnglish: speech.Size(speech.ThaiEnglish), speech.Every: speech.Size(speech.Every)},
		"lastError": state.LastError, "retryAt": retryAt, "current": current, "ffmpeg": s.ffmpeg() != "",
	}
	var done, failed, long, queued, left, seconds int64
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='done'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='long'),0),COALESCE(SUM(status='queued'),0) FROM tgdl_transcripts`).Scan(&done, &failed, &long, &queued)
	if err != nil {
		return nil, err
	}
	// Everything without a text: what the button for older files would send.
	err = s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(d.media_duration_ms),0)/1000 FROM downloads d LEFT JOIN tgdl_transcripts t ON t.download_id=d.id
		WHERE (t.download_id IS NULL OR t.status='failed') AND ((d.file_type='audio' AND ?) OR (d.file_type='video' AND ?))
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`, state.Audio, state.Video).Scan(&left, &seconds)
	if err != nil {
		return nil, err
	}
	view["done"], view["failed"], view["tooLong"], view["queued"], view["left"], view["leftSeconds"] = done, failed, long, queued, left, seconds
	return view, nil
}

func (s *speechService) writeView(w http.ResponseWriter, r *http.Request) {
	view, err := s.view(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text status is not available")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *speechService) handleGet(w http.ResponseWriter, r *http.Request) { s.writeView(w, r) }

// handleLocal switches the built-in engine on. Its models are downloaded by
// the worker; until then files wait.
func (s *speechService) handleLocal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pack     string `json:"pack"`
		Language string `json:"language"`
		Auto     bool   `json:"auto"` // also switch new files on
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if speech.Files(body.Pack) == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "pack must be all or th-en", "code": "BAD_PACK"})
		return
	}
	if body.Language != "" && !slices.Contains(speech.Languages(body.Pack), body.Language) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "this engine does not know the language", "code": "BAD_LANGUAGE"})
		return
	}
	newest := int64(0)
	if err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.mu.Lock()
	s.state.Local, s.state.Model, s.state.Language = body.Pack, speech.ModelPrefix+body.Pack, body.Language
	s.state.Endpoint, s.state.URL, s.state.Key, s.state.Plain, s.state.LastError = "", "", "", false, ""
	if body.Auto && !s.state.Auto {
		s.state.Auto = true
		if !s.state.Existing {
			s.state.Since = newest
		}
	}
	s.tries = map[int64]int{}
	s.stopLocked()
	err := s.saveLocked(r.Context())
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.writeView(w, r)
}

// handleEngine connects an engine. It is asked first, so that a wrong
// address, key or model shows up here and not on every file.
func (s *speechService) handleEngine(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL      string  `json:"url"`
		Key      *string `json:"key"`   // absent: keep the stored one
		Model    string  `json:"model"` // may be empty for this program on another computer
		Language string  `json:"language"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	refuse := func(status int, code, message string) {
		writeJSON(w, status, map[string]any{"error": message, "code": code})
	}
	endpoint, err := asr.Endpoint(body.URL)
	if err != nil {
		refuse(http.StatusBadRequest, "BAD_URL", err.Error())
		return
	}
	body.Model, body.Language = strings.TrimSpace(body.Model), strings.TrimSpace(body.Language)
	if len(body.Model) > 200 {
		refuse(http.StatusBadRequest, "NO_MODEL", "the model name is missing")
		return
	}
	if body.Language != "" && !speechLanguage.MatchString(body.Language) {
		refuse(http.StatusBadRequest, "BAD_LANGUAGE", "language must be a code like en or th")
		return
	}
	s.mu.Lock()
	next := s.state
	s.mu.Unlock()
	if body.Key != nil {
		if next.Key, err = s.sealKey(r.Context(), strings.TrimSpace(*body.Key)); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "the key could not be stored")
			return
		}
	} else if !sameOrigin(next.Endpoint, endpoint) {
		next.Key = "" // a key goes only to the server it was entered for
	}
	next.Endpoint, next.URL, next.Model, next.Language = endpoint, strings.TrimSpace(body.URL), body.Model, body.Language
	engine, err := s.engine(r.Context(), next)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the stored key cannot be read; enter it again")
		return
	}
	// The first request may load the model.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	model, plain, err := checkEngine(ctx, engine)
	var answer *asr.Error
	if body.Model == "" && model == "" && (err == nil || errors.As(err, &answer) && (answer.Status == http.StatusBadRequest || answer.Status == http.StatusUnprocessableEntity)) {
		refuse(http.StatusBadRequest, "NO_MODEL", "the model name is missing")
		return
	}
	if model != "" {
		next.Model = model
	}
	if err != nil {
		code := "ENGINE_REFUSED"
		switch {
		case asr.Unreachable(err):
			code = "ENGINE_UNREACHABLE"
		case errors.Is(err, context.DeadlineExceeded):
			code = "ENGINE_SLOW"
		case !errors.As(err, &answer):
			code = "NOT_AN_ENGINE"
		case answer.Status == http.StatusUnauthorized || answer.Status == http.StatusForbidden:
			code = "BAD_KEY"
		}
		// Not a 5xx: some reverse proxies replace the body of those.
		refuse(http.StatusUnprocessableEntity, code, err.Error())
		return
	}
	s.mu.Lock()
	// Switches flipped while the engine was asked stay as they are now.
	s.state.Endpoint, s.state.URL, s.state.Key, s.state.Model, s.state.Language = next.Endpoint, next.URL, next.Key, next.Model, next.Language
	s.state.Plain, s.state.LastError, s.state.Local = plain, "", ""
	s.tries = map[int64]int{}
	s.stopLocked()
	err = s.saveLocked(r.Context())
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.writeView(w, r)
}

func sameOrigin(a, b string) bool {
	x, err1 := url.Parse(a)
	y, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

func (s *speechService) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Auto       *bool `json:"auto"`
		Audio      *bool `json:"audio"`
		Video      *bool `json:"video"`
		MaxMinutes *int  `json:"maxMinutes"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if body.MaxMinutes != nil && (*body.MaxMinutes < 0 || *body.MaxMinutes > 100000) {
		writeJSONError(w, http.StatusBadRequest, "maxMinutes must be a number from 0 to 100000")
		return
	}
	newest := int64(0)
	if err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	if body.MaxMinutes != nil {
		// Judged again by the new limit.
		if _, err := s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_transcripts WHERE status=?`, speechLong); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
			return
		}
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
	for _, field := range []struct{ to, from *bool }{{&s.state.Audio, body.Audio}, {&s.state.Video, body.Video}} {
		if field.from != nil {
			*field.to = *field.from
		}
	}
	if body.MaxMinutes != nil {
		s.state.MaxMinutes = *body.MaxMinutes
	}
	err := s.saveLocked(r.Context())
	s.poke()
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.writeView(w, r)
}

// handleRemove forgets the engine and its key, and deletes the models of the
// built-in one. Texts stay.
func (s *speechService) handleRemove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.state.Endpoint, s.state.URL, s.state.Key, s.state.Model, s.state.Language, s.state.LastError = "", "", "", "", "", ""
	s.state.Local = ""
	s.state.Plain, s.state.Auto, s.state.Existing = false, false, false
	s.stopLocked()
	err := s.saveLocked(r.Context())
	s.mu.Unlock()
	if err == nil {
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_transcripts WHERE status=?`, speechQueued)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.writeView(w, r)
}

// handleExisting starts or stops the pass over the files from before.
func (s *speechService) handleExisting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Run bool `json:"run"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	newest := int64(0)
	err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest)
	if err == nil && body.Run { // files that failed get another chance
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_transcripts WHERE status=?`, speechFailed)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "speech to text could not be started")
		return
	}
	s.mu.Lock()
	if body.Run && !s.state.connected() {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no engine is connected", "code": "NOT_CONNECTED"})
		return
	}
	if body.Run != s.state.Existing {
		s.state.Existing = body.Run
		if !s.state.Auto {
			s.state.Since = newest
		}
		s.missing, s.tries = map[int64]time.Time{}, map[int64]int{}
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
		writeJSONError(w, http.StatusInternalServerError, "speech to text settings could not be saved")
		return
	}
	s.writeView(w, r)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusNotFound, "no such file")
		return 0, false
	}
	return id, true
}

func (s *speechService) writeTranscript(w http.ResponseWriter, r *http.Request, id int64) {
	var status, segments, language, model, problem string
	err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT status,segments,language,model,error FROM tgdl_transcripts WHERE download_id=?`, id).Scan(&status, &segments, &language, &model, &problem)
	if errors.Is(err, sql.ErrNoRows) || status == speechLong || status == speechRemoved {
		status, segments = "none", "[]"
	} else if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the transcript could not be read")
		return
	}
	session, _ := auth.SessionFromContext(r.Context())
	admin := session.Role == "admin"
	if !admin && status != speechDone {
		status, problem = "none", ""
	}
	answer := map[string]any{"status": status, "segments": json.RawMessage(segments), "language": language, "model": model, "error": problem}
	if admin {
		s.mu.Lock()
		answer["available"] = s.state.connected()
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

func (s *speechService) handleTranscript(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		s.writeTranscript(w, r, id)
	}
}

// handleTranscribe puts one file first in line, whatever the settings say
// about its type, age or length. A text it has is replaced when the new one
// is there.
func (s *speechService) handleTranscribe(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	connected, running := s.state.connected(), s.current != nil && s.current.ID == id
	s.mu.Unlock()
	if !connected {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "no engine is connected", "code": "NOT_CONNECTED"})
		return
	}
	if s.ffmpeg() == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "ffmpeg is not installed on the server", "code": "NO_FFMPEG"})
		return
	}
	if !running {
		res, err := s.app.db.Writer.ExecContext(r.Context(), `INSERT INTO tgdl_transcripts(download_id,status,updated_at) SELECT id,?,? FROM downloads WHERE id=? AND file_type IN ('audio','video','document')
			ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,updated_at=excluded.updated_at,error=''`, speechQueued, time.Now().UnixMilli(), id)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "the file could not be queued")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeJSONError(w, http.StatusNotFound, "no such video or sound file")
			return
		}
		s.mu.Lock()
		delete(s.tries, id)
		s.waits, s.retryAt = 0, time.Time{} // somebody is waiting: try now
		s.mu.Unlock()
		s.poke()
	}
	s.writeTranscript(w, r, id)
}

// handleForget deletes the text of one file, or takes the file out of line.
func (s *speechService) handleForget(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// Only a second try is in line: the text from before stays.
	res, err := s.app.db.Writer.ExecContext(r.Context(), `UPDATE tgdl_transcripts SET status=? WHERE download_id=? AND status=? AND text<>''`, speechDone, id, speechQueued)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = s.store(r.Context(), id, speechRow{status: speechRemoved})
		}
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the transcript could not be deleted")
		return
	}
	s.mu.Lock()
	if s.current != nil && s.current.ID == id {
		s.current.cancel()
		s.current = nil
	}
	s.mu.Unlock()
	s.writeTranscript(w, r, id)
}
