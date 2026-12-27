package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speech"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Speech to text: one worker gives the sound of videos and voice messages to
// the built-in engine, or to one the operator connected, and keeps the text (tgdl_transcripts).
// What is left to do is read from the library each time, so a restart needs
// no queue. A file somebody asked for goes first, then newest first.

const (
	speechKey        = "speech_to_text"
	speechEvery      = time.Minute
	speechMaxMinutes = 120              // longer files only when asked for
	speechMissingFor = 1 * time.Hour    // until a file that is not there is tried again
	speechMaxWait    = 30 * time.Minute // between tries while the engine is down
	speechTries      = 3                // before a file counts as the problem
)

// Row states. "long" was over the length limit and never sent; "removed"
// keeps a text the operator deleted from being made again.
const (
	speechQueued  = "queued"
	speechDone    = "done"
	speechFailed  = "failed"
	speechLong    = "long"
	speechRemoved = "removed"
)

type speechState struct {
	Local      string `json:"local"` // the pack of the built-in engine; empty: another engine
	Endpoint   string `json:"endpoint"`
	URL        string `json:"url"` // as typed
	Key        string `json:"key"` // sealed, base64
	Model      string `json:"model"`
	Language   string `json:"language"`
	Plain      bool   `json:"plain"`
	Auto       bool   `json:"auto"`
	Audio      bool   `json:"audio"`
	Video      bool   `json:"video"`
	MaxMinutes int    `json:"maxMinutes"`
	Since      int64  `json:"since"`    // files after this id are new
	Existing   bool   `json:"existing"` // also the files before it
	LastError  string `json:"lastError"`
}

func (s *speechState) connected() bool { return s.Endpoint != "" || s.Local != "" }

// speechEngine writes down one part of a recording; see asr.Engine.
type speechEngine interface {
	TranscribeAll(ctx context.Context, samples []int16) (result asr.Result, windows bool, err error)
}

type speechDownload struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

type speechCurrent struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Progress int    `json:"progress"` // percent, -1 while the length is unknown
	cancel   context.CancelFunc
}

type speechService struct {
	app    *App
	client *http.Client
	local  *speech.Engine
	// Downloads follow redirects, engines do not get to.
	downloads *http.Client

	mu      sync.Mutex // guards everything below
	state   speechState
	current *speechCurrent
	fetch   *speechDownload
	stop    context.CancelFunc  // of the download
	missing map[int64]time.Time // files that were not there: when
	tries   map[int64]int
	waits   int // engine failures in a row
	retryAt time.Time

	wake     chan struct{}
	ffmpeg   func() string
	patience []time.Duration
}

func newSpeechService(a *App) *speechService {
	return &speechService{
		app: a, client: asr.NewHTTPClient(), local: speech.New(filepath.Join(a.dataDir, "speech")), downloads: &http.Client{}, wake: make(chan struct{}, 1), ffmpeg: seekbar.FFmpegPath,
		patience: []time.Duration{5 * time.Second, 20 * time.Second, time.Minute},
		state:    defaultSpeechState(), missing: map[int64]time.Time{}, tries: map[int64]int{},
	}
}

func defaultSpeechState() speechState {
	return speechState{Audio: true, Video: true, MaxMinutes: speechMaxMinutes}
}

func (s *speechService) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, speechKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	state := defaultSpeechState()
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
	return nil
}

func (s *speechService) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, speechKey, string(raw), time.Now().UnixMilli())
	return err
}

func (s *speechService) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current != nil && s.state.Local != ""
}

func (s *speechService) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *speechService) run(ctx context.Context) {
	ticker := time.NewTicker(speechEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for s.step(ctx) {
		}
		s.local.Rest()
		s.mu.Lock()
		unused := s.state.Local == ""
		s.mu.Unlock()
		if unused {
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

// engine is a copy of the connection, ready to use.
func (s *speechService) engine(ctx context.Context, state speechState) (*asr.Engine, error) {
	engine := &asr.Engine{Endpoint: state.Endpoint, Model: state.Model, Language: state.Language, Plain: state.Plain, HTTP: s.client}
	if state.Key == "" {
		return engine, nil
	}
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return nil, err
	}
	blob, err := base64.StdEncoding.DecodeString(state.Key)
	if err != nil {
		return nil, err
	}
	value, err := backup.OpenSecret(blob, secret)
	if err != nil {
		return nil, err
	}
	engine.Key, _ = value["key"].(string)
	return engine, nil
}

func (s *speechService) sealKey(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := backup.SealSecret(map[string]any{"key": key}, secret)
	return base64.StdEncoding.EncodeToString(blob), err
}

type speechFile struct {
	id      int64
	name    string
	hash    string
	path    string
	archive string // storage location, when the file was moved there
	asked   bool
}

// step works on one file; false when there is nothing to do right now.
func (s *speechService) step(ctx context.Context) bool {
	s.mu.Lock()
	state, wait := s.state, time.Until(s.retryAt)
	s.mu.Unlock()
	if ctx.Err() != nil || !state.connected() || wait > 0 || s.ffmpeg() == "" {
		return false
	}
	if missing := s.local.Missing(speech.Files(state.Local)); len(missing) > 0 {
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
	s.publish()
	err = s.transcribe(work, state, file)
	stopped := work.Err() != nil
	s.mu.Lock()
	s.current = nil
	s.mu.Unlock()
	defer s.publish()
	if stopped {
		return ctx.Err() == nil // cancelled for this file only: go on
	}
	if err != nil {
		s.problem(ctx, state, file, err)
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tries, file.id)
	s.waits = 0
	if s.state.LastError != "" {
		s.state.LastError = ""
		_ = s.saveLocked(ctx)
	}
	return true
}

// download fetches the models of the built-in engine; false when it has to
// wait before the next try.
func (s *speechService) download(ctx context.Context, state speechState, files []speech.File) bool {
	total := speech.Size(state.Local)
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
	s.publish()
	defer s.publish()
	shown := time.Now()
	var err error
	for _, f := range files {
		err = s.local.Fetch(work, s.downloads, f, func(done int64) {
			s.mu.Lock()
			s.fetch = &speechDownload{Done: before + done, Total: total}
			s.mu.Unlock()
			if time.Since(shown) > 500*time.Millisecond {
				shown = time.Now()
				s.publish()
			}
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
		s.pause(ctx, state, err, 0)
		return false
	}
	s.mu.Lock()
	s.waits = 0
	if s.state.LastError != "" {
		s.state.LastError = ""
		_ = s.saveLocked(ctx)
	}
	s.mu.Unlock()
	return true
}

// next picks the file to work on, or nil.
func (s *speechService) next(ctx context.Context, state speechState) (*speechFile, error) {
	const columns = `d.id,COALESCE(d.file_name,''),COALESCE(d.file_hash,''),COALESCE(NULLIF(d.file_path,''),d.archive_path,''),
		CASE WHEN COALESCE(d.file_path,'')='' THEN COALESCE(d.archive_location,'') ELSE '' END`
	file, err := s.firstThere(ctx, true, `SELECT `+columns+` FROM tgdl_transcripts t JOIN downloads d ON d.id=t.download_id WHERE t.status=? ORDER BY t.updated_at, d.id`, speechQueued)
	if file != nil || err != nil {
		return file, err
	}
	var kinds []string
	if state.Audio {
		kinds = append(kinds, "'audio'")
	}
	if state.Video {
		kinds = append(kinds, "'video'")
	}
	if len(kinds) == 0 || (!state.Auto && !state.Existing) {
		return nil, nil
	}
	newer, args := "", []any{}
	switch {
	case !state.Existing:
		newer, args = ` AND d.id>?`, append(args, state.Since)
	case !state.Auto:
		newer, args = ` AND d.id<=?`, append(args, state.Since)
	}
	return s.firstThere(ctx, false, `SELECT `+columns+` FROM downloads d LEFT JOIN tgdl_transcripts t ON t.download_id=d.id
		WHERE t.download_id IS NULL AND d.file_type IN (`+strings.Join(kinds, ",")+`)
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`+newer+` ORDER BY d.id DESC`, args...)
}

// firstThere skips files that were not on disk a short while ago.
func (s *speechService) firstThere(ctx context.Context, asked bool, query string, args ...any) (*speechFile, error) {
	rows, err := s.app.db.Reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		file := speechFile{asked: asked}
		if err := rows.Scan(&file.id, &file.name, &file.hash, &file.path, &file.archive); err != nil {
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
func (s *speechService) finishExisting(ctx context.Context, state speechState) {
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
	s.publish()
}

var errSpeechMissing = errors.New("the file is not on this server right now")

func (s *speechService) source(ctx context.Context, file *speechFile) (string, error) {
	if file.archive == "" {
		path, err := s.app.seekbarSource(file.path)
		if err != nil {
			return "", errSpeechMissing
		}
		return path, nil
	}
	location, err := s.app.archiveLocation(ctx, file.archive)
	if err != nil || !archiveLocationOnline(location) {
		return "", errSpeechMissing
	}
	f, err := openMedia(location.Path, file.path) // checks that it stays inside
	if err != nil {
		return "", errSpeechMissing
	}
	f.Close()
	name, err := mediaName(file.path)
	if err != nil {
		return "", errSpeechMissing
	}
	return filepath.Join(location.Path, name), nil
}

type speechRow struct {
	status, language, model, problem string
	segments                         []asr.Segment
}

func (s *speechService) transcribe(ctx context.Context, state speechState, file *speechFile) error {
	if row := s.sameFile(ctx, state, file); row != nil {
		return s.store(ctx, file.id, *row)
	}
	path, err := s.source(ctx, file)
	if err != nil {
		return err
	}
	length, err := seekbar.ProbeDuration(ctx, path)
	if err != nil {
		length = 0 // unknown; ffmpeg decides whether the file is readable
	}
	if !file.asked && state.MaxMinutes > 0 && length > float64(state.MaxMinutes)*60 {
		return s.store(ctx, file.id, speechRow{status: speechLong})
	}
	var engine speechEngine = s.local.Recording(state.Local, state.Language)
	if state.Local == "" {
		if engine, err = s.engine(ctx, state); err != nil {
			return err
		}
	}
	reader, err := asr.Open(ctx, s.ffmpeg(), path)
	if err != nil {
		return err
	}
	defer reader.Close()
	row := speechRow{status: speechDone, language: state.Language, model: state.Model, segments: []asr.Segment{}}
	for {
		samples, start, err := reader.Next()
		if errors.Is(err, io.EOF) || errors.Is(err, asr.ErrNoAudio) {
			return s.store(ctx, file.id, row)
		}
		if err != nil {
			return &speechFileError{err}
		}
		if !asr.Silent(samples) {
			result, windows, err := s.ask(ctx, engine, samples, start > 0)
			if err != nil {
				return err
			}
			for _, segment := range result.Segments {
				segment.Start += start
				segment.End += start
				row.segments = append(row.segments, segment)
			}
			if row.language == "" {
				row.language = truncateRunes(result.Language, 40)
			}
			if windows {
				s.learnPlain(ctx, state)
			}
		}
		if length > 0 {
			seconds := float64(start)/1000 + float64(len(samples))/asr.SampleRate
			s.progress(file.id, min(99, int(seconds/length*100)))
		}
	}
}

// ask sends one part. In the middle of a file it waits for an engine that is
// busy or restarting, so that the parts before are not sent again.
func (s *speechService) ask(ctx context.Context, engine speechEngine, samples []int16, patient bool) (asr.Result, bool, error) {
	for _, wait := range s.patience {
		result, windows, err := engine.TranscribeAll(ctx, samples)
		var answer *asr.Error
		if err == nil || !patient || errors.As(err, &answer) && answer.Status < 500 && answer.Status != http.StatusTooManyRequests {
			return result, windows, err
		}
		if answer != nil {
			wait = min(max(wait, answer.RetryAfter), 10*time.Minute)
		}
		select {
		case <-ctx.Done():
			return result, windows, ctx.Err()
		case <-time.After(wait):
		}
	}
	return engine.TranscribeAll(ctx, samples)
}

// sameFile is the transcript of an identical file from another chat.
func (s *speechService) sameFile(ctx context.Context, state speechState, file *speechFile) *speechRow {
	if file.hash == "" || file.asked {
		return nil
	}
	row, raw := speechRow{status: speechDone, model: state.Model}, ""
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT t.language,t.segments FROM downloads d JOIN tgdl_transcripts t ON t.download_id=d.id
		WHERE d.file_hash=? AND d.id<>? AND t.status=? AND t.model=? LIMIT 1`, file.hash, file.id, speechDone, state.Model).Scan(&row.language, &raw)
	if err != nil || json.Unmarshal([]byte(raw), &row.segments) != nil {
		return nil
	}
	return &row
}

// speechFileError is about the file, not about the engine.
type speechFileError struct{ error }

func (e *speechFileError) Unwrap() error { return e.error }

func (s *speechService) learnPlain(ctx context.Context, state speechState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Endpoint == state.Endpoint && s.state.Model == state.Model && !s.state.Plain {
		s.state.Plain = true
		_ = s.saveLocked(ctx)
	}
}

func (s *speechService) store(ctx context.Context, id int64, row speechRow) error {
	texts := make([]string, len(row.segments))
	for i, segment := range row.segments {
		texts[i] = segment.Text
	}
	if row.segments == nil {
		row.segments = []asr.Segment{}
	}
	segments, err := json.Marshal(row.segments)
	if err != nil {
		return err
	}
	// The date of the message where it is known, so that a search lists
	// messages and speech in one order. No row when the file was deleted
	// meanwhile.
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_transcripts(download_id,status,date,text,segments,language,model,error,updated_at)
		SELECT d.id,?,COALESCE((SELECT m.date FROM tgdl_chat_messages m WHERE m.group_id=d.group_id AND m.message_id=d.message_id AND m.date>0),CAST(strftime('%s',d.created_at) AS INTEGER),0),?,?,?,?,?,?
		FROM downloads d WHERE d.id=?
		ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,date=excluded.date,text=excluded.text,segments=excluded.segments,language=excluded.language,model=excluded.model,error=excluded.error,updated_at=excluded.updated_at`,
		row.status, strings.Join(texts, " "), string(segments), row.language, row.model, truncateRunes(row.problem, 500), time.Now().UnixMilli(), id)
	if err == nil {
		s.app.hub.Broadcast(ws.Event{Type: "transcript", Flat: true, Payload: map[string]any{"downloadId": id, "status": row.status}, Roles: []string{"admin"}})
		poke(s.app.automations.wake)
	}
	return err
}

// problem decides whether the file or the engine is at fault. A file is set
// aside; an engine is left alone for a while and the file stays in line.
func (s *speechService) problem(ctx context.Context, state speechState, file *speechFile, err error) {
	var answer *asr.Error
	var about *speechFileError
	fail := func() {
		s.logf("%s (%d): %v", file.name, file.id, err)
		// A second try that fails leaves the text from before.
		res, storeErr := s.app.db.Writer.ExecContext(ctx, `UPDATE tgdl_transcripts SET status=?,error=? WHERE download_id=? AND text<>''`, speechDone, truncateRunes(err.Error(), 500), file.id)
		kept := int64(0)
		if storeErr == nil {
			kept, _ = res.RowsAffected()
		}
		if kept == 0 && storeErr == nil {
			storeErr = s.store(ctx, file.id, speechRow{status: speechFailed, model: state.Model, problem: err.Error()})
		}
		if storeErr != nil {
			s.logf("%v", storeErr)
			s.pause(ctx, state, storeErr, 0)
		}
		s.mu.Lock()
		delete(s.tries, file.id)
		s.mu.Unlock()
	}
	switch {
	case errors.Is(err, errSpeechMissing):
		if file.asked {
			fail()
			return
		}
		s.mu.Lock()
		s.missing[file.id] = time.Now()
		s.mu.Unlock()
		return
	case errors.As(err, &about):
		fail()
		return
	case errors.As(err, &answer):
		// Busy, or still getting ready: the file is not to blame.
		if answer.Status == http.StatusTooManyRequests || answer.Status == http.StatusServiceUnavailable && answer.RetryAfter > 0 {
			s.pause(ctx, state, err, answer.RetryAfter)
			return
		}
		if answer.Status >= 300 && answer.Status < 500 {
			// Does it refuse this file, or everything?
			engine, engineErr := s.engine(ctx, state)
			if engineErr == nil {
				_, _, engineErr = checkEngine(ctx, engine)
			}
			if engineErr == nil {
				fail()
			} else {
				s.pause(ctx, state, engineErr, 0)
			}
			return
		}
	case asr.Unreachable(err):
		s.pause(ctx, state, err, 0)
		return
	}
	s.mu.Lock()
	s.tries[file.id]++
	last := s.tries[file.id] >= speechTries
	s.mu.Unlock()
	if last {
		fail()
	}
	s.pause(ctx, state, err, 0)
}

func (s *speechService) pause(ctx context.Context, state speechState, err error, wait time.Duration) {
	s.logf("%v", err)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Local != state.Local || s.state.Endpoint != state.Endpoint || s.state.Model != state.Model || s.state.Key != state.Key {
		return // another engine by now
	}
	if wait <= 0 {
		wait = min(speechMaxWait, time.Minute<<min(s.waits, 10))
	}
	s.waits++
	s.retryAt = time.Now().Add(wait)
	s.state.LastError = truncateRunes(err.Error(), 500)
	_ = s.saveLocked(ctx)
}

// checkEngine sends a second of silence and learns what the engine offers.
// model is its name when it is this program on another computer.
func checkEngine(ctx context.Context, engine *asr.Engine) (model string, plain bool, err error) {
	probe := *engine
	probe.Plain = false
	silence := make([]int16, asr.SampleRate)
	result, err := probe.Ask(ctx, silence)
	if err == nil {
		return result.Model, false, nil
	}
	var answer *asr.Error
	if !errors.As(err, &answer) || (answer.Status != http.StatusBadRequest && answer.Status != http.StatusUnprocessableEntity) {
		return "", false, err
	}
	probe.Plain = true
	if _, plainErr := probe.Ask(ctx, silence); plainErr != nil {
		return "", false, plainErr
	}
	return "", true, nil
}

func (s *speechService) progress(id int64, percent int) {
	s.mu.Lock()
	changed := s.current != nil && s.current.ID == id && s.current.Progress != percent
	if changed {
		s.current.Progress = percent
	}
	s.mu.Unlock()
	if changed {
		s.publish()
	}
}

// publish tells open dashboards to look again.
func (s *speechService) publish() {
	s.mu.Lock()
	current := s.current
	payload := map[string]any{"current": nil, "download": s.fetch}
	if current != nil {
		payload["current"] = map[string]any{"id": current.ID, "name": current.Name, "progress": current.Progress}
	}
	s.mu.Unlock()
	s.app.hub.Broadcast(ws.Event{Type: "speech_status", Flat: true, Payload: payload, Roles: []string{"admin"}})
}

// stopLocked ends the file in work; the worker goes on with what the
// settings say now.
func (s *speechService) stopLocked() {
	if s.current != nil {
		s.current.cancel()
	}
	if s.stop != nil {
		s.stop()
	}
	s.waits, s.retryAt = 0, time.Time{}
	s.poke()
}

func (s *speechService) logf(format string, args ...any) {
	if s.app.output != nil {
		fmt.Fprintf(s.app.output, "Speech to text: "+format+"\n", args...)
	}
}
