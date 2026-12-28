package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ocr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// A picture worker takes the photos and videos of the library one after the
// other to a built-in engine and keeps what it finds in a table of its own.
// What is left to do is read from the library each time; a file somebody
// asked for goes first, then newest first.

const (
	pictureModel    = "built-in/"
	pictureNotSaved = "the settings could not be saved"
)

type pictureState struct {
	Pack      string `json:"pack"` // empty: off
	Auto      bool   `json:"auto"`
	Photo     bool   `json:"photo"`
	Video     bool   `json:"video"`
	Since     int64  `json:"since"`    // files after this id are new
	Existing  bool   `json:"existing"` // also the files before it
	LastError string `json:"lastError"`
}

// textReaders is what the reader of every script is noted as. It gets a new
// name when it learns more, so that files read before can be read again.
const textReaders = pictureModel + ocr.Every + "-2"

func (s pictureState) model() string {
	if s.Pack == ocr.Every {
		return textReaders
	}
	return pictureModel + s.Pack
}

type pictureJob struct {
	speechFile
	kind string
}

// pictureEngine is the part of an engine that is not about its results.
type pictureEngine interface {
	Missing([]modelfile.File) []modelfile.File
	Fetch(context.Context, *http.Client, modelfile.File, func(done int64)) error
	Use(threads int)
	Rest()
	Remove() error
}

type pictureWorker struct {
	app       *App
	key       string // of the settings in kv
	table     string // download_id, status, model, error, updated_at and the results
	event     string // open pages hear; with _status, how far it is
	title     string
	local     pictureEngine
	packs     []string
	files     func(pack string) []modelfile.File // nil: no such pack
	again     func(pack string) string           // SQL for results worth doing again with the older files; may be nil
	work      func(context.Context, pictureState, *pictureJob) error
	fail      func(ctx context.Context, id int64, model, problem string) error
	status    func(context.Context) (map[string]any, error)
	answer    func(w http.ResponseWriter, r *http.Request, id int64) // answers with the results of a file
	downloads *http.Client

	mu      sync.Mutex // guards everything below
	state   pictureState
	current *speechCurrent
	fetch   *speechDownload
	stop    context.CancelFunc  // of the download
	missing map[int64]time.Time // files that were not there: when
	waits   int                 // failures in a row that are no file's fault
	retryAt time.Time
	shown   time.Time // when open pages last heard of progress

	wake   chan struct{}
	ffmpeg func() string
}

func newPictureWorker(a *App, local pictureEngine) *pictureWorker {
	return &pictureWorker{
		app: a, local: local, downloads: &http.Client{}, wake: make(chan struct{}, 1), ffmpeg: seekbar.FFmpegPath,
		state: pictureState{Photo: true, Video: true}, missing: map[int64]time.Time{},
	}
}

func (s *pictureWorker) size(pack string) (total int64) {
	for _, f := range s.files(pack) {
		total += f.Size
	}
	return total
}

func (s *pictureWorker) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, s.key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := json.Unmarshal([]byte(raw), &s.state); err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	return nil
}

func (s *pictureWorker) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, s.key, string(raw), time.Now().UnixMilli())
	return err
}

func (s *pictureWorker) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *pictureWorker) run(ctx context.Context) {
	ticker := time.NewTicker(speechEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for s.step(ctx) {
		}
		s.local.Rest()
		s.mu.Lock()
		off := s.state.Pack == ""
		s.mu.Unlock()
		if off {
			if err := s.local.Remove(); err != nil {
				s.logf("%v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// step works on one file; false when there is nothing to do right now.
func (s *pictureWorker) step(ctx context.Context) bool {
	s.mu.Lock()
	state, wait := s.state, time.Until(s.retryAt)
	s.mu.Unlock()
	if ctx.Err() != nil || state.Pack == "" || wait > 0 {
		return false
	}
	if missing := s.local.Missing(s.files(state.Pack)); len(missing) > 0 {
		return s.download(ctx, state, missing)
	}
	file, err := s.next(ctx, state)
	if err != nil {
		s.logf("looking for files failed: %v", err)
		return false
	}
	if file == nil {
		s.finishExisting(ctx, state)
		return false
	}
	done, ok := s.app.beginMaintenance()
	if !ok {
		return false
	}
	defer done()
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.state != state { // changed while looking
		s.mu.Unlock()
		return true
	}
	s.current = &speechCurrent{ID: file.id, Name: file.name, Progress: -1, cancel: cancel}
	s.mu.Unlock()
	s.publish(file.asked)
	err = s.work(work, state, file)
	stopped := work.Err() != nil
	s.mu.Lock()
	s.current = nil
	s.mu.Unlock()
	defer s.publish(file.asked)
	if stopped {
		return ctx.Err() == nil // cancelled for this file only: go on
	}
	if errors.Is(err, errSpeechMissing) && !file.asked {
		s.mu.Lock()
		s.missing[file.id] = time.Now()
		s.mu.Unlock()
		return true
	}
	if err != nil {
		s.logf("%s (%d): %v", file.name, file.id, err)
		if err = s.fail(ctx, file.id, state.model(), err.Error()); err != nil {
			s.pause(ctx, err)
			return false
		}
		return true
	}
	s.settle(ctx)
	return true
}

// settle forgets a problem that is over.
func (s *pictureWorker) settle(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waits = 0
	if s.state.LastError != "" {
		s.state.LastError = ""
		_ = s.saveLocked(ctx)
	}
}

func (s *pictureWorker) pause(ctx context.Context, err error) {
	s.logf("%v", err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryAt = time.Now().Add(min(speechMaxWait, time.Minute<<min(s.waits, 10)))
	s.waits++
	s.state.LastError = truncateRunes(err.Error(), 500)
	_ = s.saveLocked(ctx)
}

// download fetches the models; false when it has to wait before the next try.
func (s *pictureWorker) download(ctx context.Context, state pictureState, files []modelfile.File) bool {
	total := s.size(state.Pack)
	before := total
	for _, f := range files {
		before -= f.Size
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.state != state {
		s.mu.Unlock()
		return true
	}
	s.fetch, s.stop = &speechDownload{Done: before, Total: total}, cancel
	s.mu.Unlock()
	s.publish(true)
	defer s.publish(true)
	var err error
	for _, f := range files {
		err = s.local.Fetch(work, s.downloads, f, func(done int64) {
			s.mu.Lock()
			s.fetch = &speechDownload{Done: before + done, Total: total}
			s.mu.Unlock()
			s.publish(false)
		})
		if err != nil {
			break
		}
		before += f.Size
	}
	stopped := work.Err() != nil
	s.mu.Lock()
	s.fetch, s.stop = nil, nil
	s.mu.Unlock()
	if stopped {
		return ctx.Err() == nil
	}
	if err != nil {
		s.pause(ctx, err)
		return false
	}
	s.settle(ctx)
	return true
}

// outdated are the results an earlier version found with less, as SQL.
func (s *pictureWorker) outdated(pack string) string {
	if s.again == nil {
		return "0"
	}
	return "(" + s.again(pack) + ")"
}

// kinds are the files the worker takes by itself, as SQL.
func (s *pictureWorker) kinds(state pictureState) string {
	var kinds []string
	if state.Photo {
		kinds = append(kinds, "'photo'")
	}
	if state.Video && s.ffmpeg() != "" {
		kinds = append(kinds, "'video'")
	}
	return strings.Join(kinds, ",")
}

// pictureColumns are what firstThere reads.
const pictureColumns = `d.id,COALESCE(d.file_name,''),COALESCE(d.file_hash,''),COALESCE(NULLIF(d.file_path,''),d.archive_path,''),
		CASE WHEN COALESCE(d.file_path,'')='' THEN COALESCE(d.archive_location,'') ELSE '' END,COALESCE(d.file_type,'')`

// next picks the file to work on, or nil.
func (s *pictureWorker) next(ctx context.Context, state pictureState) (*pictureJob, error) {
	file, err := s.firstThere(ctx, true, `SELECT `+pictureColumns+` FROM `+s.table+` t JOIN downloads d ON d.id=t.download_id WHERE t.status=? ORDER BY t.updated_at, d.id`, speechQueued)
	if file != nil || err != nil {
		return file, err
	}
	kinds := s.kinds(state)
	if kinds == "" || (!state.Auto && !state.Existing) {
		return nil, nil
	}
	newer, args, again := "", []any{}, ""
	if state.Existing {
		again = ` OR ` + s.outdated(state.Pack)
	}
	switch {
	case !state.Existing:
		newer, args = ` AND d.id>?`, append(args, state.Since)
	case !state.Auto:
		newer, args = ` AND d.id<=?`, append(args, state.Since)
	}
	return s.firstThere(ctx, false, `SELECT `+pictureColumns+` FROM downloads d LEFT JOIN `+s.table+` t ON t.download_id=d.id
		WHERE (t.download_id IS NULL`+again+`) AND d.file_type IN (`+kinds+`)
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`+newer+` ORDER BY d.id DESC`, args...)
}

// firstThere skips files that were not on disk a short while ago.
func (s *pictureWorker) firstThere(ctx context.Context, asked bool, query string, args ...any) (*pictureJob, error) {
	rows, err := s.app.db.Reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		file := pictureJob{speechFile: speechFile{asked: asked}}
		if err := rows.Scan(&file.id, &file.name, &file.hash, &file.path, &file.archive, &file.kind); err != nil {
			return nil, err
		}
		s.mu.Lock()
		at, gone := s.missing[file.id]
		if gone && time.Since(at) > speechMissingFor {
			delete(s.missing, file.id)
			gone = false
		}
		s.mu.Unlock()
		if !gone || asked {
			return &file, nil
		}
	}
	return nil, rows.Err()
}

// finishExisting ends the pass over the older files once none is left.
func (s *pictureWorker) finishExisting(ctx context.Context, state pictureState) {
	s.mu.Lock()
	if !state.Existing || s.state != state {
		s.mu.Unlock()
		return
	}
	s.state.Existing = false
	if err := s.saveLocked(ctx); err != nil {
		s.logf("%v", err)
	}
	s.mu.Unlock()
	s.publish(true)
}

func (s *pictureWorker) progress(id int64, percent int) {
	s.mu.Lock()
	changed := s.current != nil && s.current.ID == id && s.current.Progress != percent
	if changed {
		s.current.Progress = percent
	}
	s.mu.Unlock()
	if changed {
		s.publish(false)
	}
}

// publish tells open dashboards to look again, at most twice a second unless
// it matters.
func (s *pictureWorker) publish(now bool) {
	s.mu.Lock()
	if !now && time.Since(s.shown) < 500*time.Millisecond {
		s.mu.Unlock()
		return
	}
	s.shown = time.Now()
	payload := map[string]any{"current": nil, "download": s.fetch}
	if c := s.current; c != nil {
		payload["current"] = map[string]any{"id": c.ID, "name": c.Name, "progress": c.Progress}
	}
	s.mu.Unlock()
	s.app.hub.Broadcast(ws.Event{Type: s.event + "_status", Flat: true, Payload: payload, Roles: []string{"admin"}})
}

// stopLocked ends the file in work; the worker goes on with what the
// settings say now.
func (s *pictureWorker) stopLocked() {
	if s.current != nil {
		s.current.cancel()
	}
	if s.stop != nil {
		s.stop()
	}
	s.waits, s.retryAt = 0, time.Time{}
	s.poke()
}

func (s *pictureWorker) logf(format string, args ...any) {
	if s.app.output != nil {
		fmt.Fprintf(s.app.output, s.title+": "+format+"\n", args...)
	}
}

// handleSave changes what is in the body. A pack switches the engine on; the
// worker downloads its models.
func (s *pictureWorker) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pack  *string `json:"pack"`
		Auto  *bool   `json:"auto"`
		Photo *bool   `json:"photo"`
		Video *bool   `json:"video"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if body.Pack != nil && s.files(*body.Pack) == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "there is no such pack", "code": "BAD_PACK"})
		return
	}
	newest := int64(0)
	if err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest); err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureNotSaved)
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
		writeJSONError(w, http.StatusInternalServerError, pictureNotSaved)
		return
	}
	s.writeView(w, r)
}

// handleRemove switches the engine off and deletes its models. Texts stay.
func (s *pictureWorker) handleRemove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.state.Pack, s.state.LastError, s.state.Auto, s.state.Existing = "", "", false, false
	s.stopLocked()
	err := s.saveLocked(r.Context())
	s.mu.Unlock()
	if err == nil {
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM `+s.table+` WHERE status=?`, speechQueued)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, pictureNotSaved)
		return
	}
	s.writeView(w, r)
}

// handleExisting starts or stops the pass over the files from before.
func (s *pictureWorker) handleExisting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Run bool `json:"run"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	newest := int64(0)
	err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest)
	if err == nil && body.Run { // files that failed get another chance
		_, err = s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM `+s.table+` WHERE status=?`, speechFailed)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the older files could not be started")
		return
	}
	s.mu.Lock()
	if body.Run && s.state.Pack == "" {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": strings.ToLower(s.title) + " is switched off", "code": "NOT_CONNECTED"})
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
		writeJSONError(w, http.StatusInternalServerError, pictureNotSaved)
		return
	}
	s.writeView(w, r)
}

// handleRead puts one file first in line, whatever the settings say about
// its type or age.
func (s *pictureWorker) handleRead(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	on, running := s.state.Pack != "", s.current != nil && s.current.ID == id
	s.mu.Unlock()
	if !on {
		writeJSON(w, http.StatusConflict, map[string]any{"error": strings.ToLower(s.title) + " is switched off", "code": "NOT_CONNECTED"})
		return
	}
	if !running {
		res, err := s.app.db.Writer.ExecContext(r.Context(), `INSERT INTO `+s.table+`(download_id,status,updated_at) SELECT id,?,? FROM downloads WHERE id=? AND file_type IN ('photo','video','gif','sticker','document')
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
	s.answer(w, r, id)
}

func (s *pictureWorker) writeView(w http.ResponseWriter, r *http.Request) {
	view, err := s.status(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the status is not available")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *pictureWorker) handleGet(w http.ResponseWriter, r *http.Request) { s.writeView(w, r) }

// progressView is what the settings show of every picture worker.
func (s *pictureWorker) progressView(ctx context.Context) (map[string]any, error) {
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
	}
	sizes := map[string]int64{}
	for _, pack := range s.packs {
		sizes[pack] = s.size(pack)
	}
	view["sizes"] = sizes
	var done, failed, queued, photos, videos, again int64
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='done'),0),COALESCE(SUM(status='failed'),0),COALESCE(SUM(status='queued'),0) FROM `+s.table).Scan(&done, &failed, &queued)
	if err != nil {
		return nil, err
	}
	// Everything not read yet: what the button for older files would send.
	err = s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(d.file_type='photo' AND t.status IS NOT 'done'),0),COALESCE(SUM(d.file_type='video' AND t.status IS NOT 'done'),0),COALESCE(SUM(t.status='done'),0) FROM downloads d LEFT JOIN `+s.table+` t ON t.download_id=d.id
		WHERE (t.download_id IS NULL OR t.status='failed' OR `+s.outdated(state.Pack)+`) AND ((d.file_type='photo' AND ?) OR (d.file_type='video' AND ?))
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`, state.Photo, state.Video && s.ffmpeg() != "").Scan(&photos, &videos, &again)
	if err != nil {
		return nil, err
	}
	view["done"], view["failed"], view["queued"], view["leftPhotos"], view["leftVideos"], view["again"] = done, failed, queued, photos, videos, again
	return view, nil
}
