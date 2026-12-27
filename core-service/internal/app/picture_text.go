package app

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ocr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Text in pictures: one worker has the built-in engine read photos and the
// frames of videos, and keeps what they say (tgdl_picture_texts). It works
// like speech to text: what is left to do is read from the library each
// time, a file somebody asked for goes first, then newest first.

const (
	pictureTextKey   = "picture_text"
	pictureTextModel = "built-in/"
	pictureMost      = 200e6 // places; larger pictures are not opened
)

type pictureTextState struct {
	Pack      string `json:"pack"` // empty: off
	Auto      bool   `json:"auto"`
	Photo     bool   `json:"photo"`
	Video     bool   `json:"video"`
	Since     int64  `json:"since"`    // files after this id are new
	Existing  bool   `json:"existing"` // also the files before it
	LastError string `json:"lastError"`
}

func (s pictureTextState) model() string { return pictureTextModel + s.Pack }

type pictureTextFile struct {
	speechFile
	kind string
}

// pictureLine is a line as it is stored; see migrate.go.
type pictureLine struct {
	Text  string `json:"t"`
	Box   []int  `json:"b,omitempty"`
	Start *int64 `json:"s,omitempty"`
	End   *int64 `json:"e,omitempty"`

	also string
}

// pictureReader is *ocr.Engine.
type pictureReader interface {
	Missing([]modelfile.File) []modelfile.File
	Fetch(context.Context, *http.Client, modelfile.File, func(done int64)) error
	Use(threads int)
	Read(ctx context.Context, pack string, img image.Image) (lines []ocr.Line, w, h int, err error)
	Video(ctx context.Context, pack, ffmpeg, path string, seconds float64, progress func(second float64)) ([]ocr.Shown, error)
	Rest()
	Remove() error
}

// newPictureReader is replaced in tests.
var newPictureReader = func(dir string) pictureReader { return ocr.New(dir) }

type pictureTextService struct {
	app       *App
	local     pictureReader
	downloads *http.Client

	mu      sync.Mutex // guards everything below
	state   pictureTextState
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

func newPictureTextService(a *App) *pictureTextService {
	return &pictureTextService{
		app: a, local: newPictureReader(filepath.Join(a.dataDir, "picture-text")), downloads: &http.Client{}, wake: make(chan struct{}, 1), ffmpeg: seekbar.FFmpegPath,
		state: pictureTextState{Photo: true, Video: true}, missing: map[int64]time.Time{},
	}
}

func (s *pictureTextService) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, pictureTextKey).Scan(&raw)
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

func (s *pictureTextService) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, pictureTextKey, string(raw), time.Now().UnixMilli())
	return err
}

func (s *pictureTextService) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *pictureTextService) run(ctx context.Context) {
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
func (s *pictureTextService) step(ctx context.Context) bool {
	s.mu.Lock()
	state, wait := s.state, time.Until(s.retryAt)
	s.mu.Unlock()
	if ctx.Err() != nil || state.Pack == "" || wait > 0 {
		return false
	}
	if missing := s.local.Missing(ocr.Files(state.Pack)); len(missing) > 0 {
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
	err = s.read(work, state, file)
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
		if err = s.store(ctx, file.id, speechFailed, state.model(), nil, err.Error()); err != nil {
			s.pause(ctx, err)
			return false
		}
		return true
	}
	s.settle(ctx)
	return true
}

// settle forgets a problem that is over.
func (s *pictureTextService) settle(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waits = 0
	if s.state.LastError != "" {
		s.state.LastError = ""
		_ = s.saveLocked(ctx)
	}
}

func (s *pictureTextService) pause(ctx context.Context, err error) {
	s.logf("%v", err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryAt = time.Now().Add(min(speechMaxWait, time.Minute<<min(s.waits, 10)))
	s.waits++
	s.state.LastError = truncateRunes(err.Error(), 500)
	_ = s.saveLocked(ctx)
}

// download fetches the models; false when it has to wait before the next try.
func (s *pictureTextService) download(ctx context.Context, state pictureTextState, files []modelfile.File) bool {
	total := ocr.Size(state.Pack)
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

// kinds are the files the worker takes by itself, as SQL.
func (s *pictureTextService) kinds(state pictureTextState) string {
	var kinds []string
	if state.Photo {
		kinds = append(kinds, "'photo'")
	}
	if state.Video && s.ffmpeg() != "" {
		kinds = append(kinds, "'video'")
	}
	return strings.Join(kinds, ",")
}

// next picks the file to work on, or nil.
func (s *pictureTextService) next(ctx context.Context, state pictureTextState) (*pictureTextFile, error) {
	const columns = `d.id,COALESCE(d.file_name,''),COALESCE(d.file_hash,''),COALESCE(NULLIF(d.file_path,''),d.archive_path,''),
		CASE WHEN COALESCE(d.file_path,'')='' THEN COALESCE(d.archive_location,'') ELSE '' END,COALESCE(d.file_type,'')`
	file, err := s.firstThere(ctx, true, `SELECT `+columns+` FROM tgdl_picture_texts t JOIN downloads d ON d.id=t.download_id WHERE t.status=? ORDER BY t.updated_at, d.id`, speechQueued)
	if file != nil || err != nil {
		return file, err
	}
	kinds := s.kinds(state)
	if kinds == "" || (!state.Auto && !state.Existing) {
		return nil, nil
	}
	newer, args := "", []any{}
	switch {
	case !state.Existing:
		newer, args = ` AND d.id>?`, append(args, state.Since)
	case !state.Auto:
		newer, args = ` AND d.id<=?`, append(args, state.Since)
	}
	return s.firstThere(ctx, false, `SELECT `+columns+` FROM downloads d LEFT JOIN tgdl_picture_texts t ON t.download_id=d.id
		WHERE t.download_id IS NULL AND d.file_type IN (`+kinds+`)
		AND (COALESCE(d.file_path,'')<>'' OR d.archive_location IS NOT NULL) AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\'`+newer+` ORDER BY d.id DESC`, args...)
}

// firstThere skips files that were not on disk a short while ago.
func (s *pictureTextService) firstThere(ctx context.Context, asked bool, query string, args ...any) (*pictureTextFile, error) {
	rows, err := s.app.db.Reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		file := pictureTextFile{speechFile: speechFile{asked: asked}}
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
func (s *pictureTextService) finishExisting(ctx context.Context, state pictureTextState) {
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

func (s *pictureTextService) read(ctx context.Context, state pictureTextState, file *pictureTextFile) error {
	if lines := s.sameFile(ctx, state, file); lines != nil {
		return s.store(ctx, file.id, speechDone, state.model(), lines, "")
	}
	path, err := s.app.speech.source(ctx, &file.speechFile)
	if err != nil {
		return err
	}
	// Transcribing already takes its half of the processor.
	if s.app.speech.busy() {
		s.local.Use(1)
	} else {
		s.local.Use(0)
	}
	lines := []pictureLine{}
	if file.kind == "video" || file.kind == "gif" {
		ffmpeg := s.ffmpeg()
		if ffmpeg == "" {
			return errors.New("ffmpeg is not installed on the server")
		}
		length, err := seekbar.ProbeDuration(ctx, path)
		if err != nil {
			length = 0 // unknown; ffmpeg decides whether the file is readable
		}
		shown, err := s.local.Video(ctx, state.Pack, ffmpeg, path, length, func(second float64) {
			if length > 0 {
				s.progress(file.id, min(99, int(second*100/length)))
			}
		})
		if err != nil && !errors.Is(err, ocr.ErrNoPicture) {
			return err
		}
		for _, l := range shown {
			lines = append(lines, pictureLine{Text: l.Text, Start: &l.Start, End: &l.End, also: l.Also})
		}
		return s.store(ctx, file.id, speechDone, state.model(), lines, "")
	}
	img, err := openPicture(ctx, path, s.ffmpeg())
	if err != nil {
		return err
	}
	found, w, h, err := s.local.Read(ctx, state.Pack, img)
	if err != nil {
		return err
	}
	for _, l := range found {
		line := pictureLine{Text: l.Text, also: l.Also}
		for _, p := range l.Box {
			line.Box = append(line.Box, thousandths(p.X, w), thousandths(p.Y, h))
		}
		lines = append(lines, line)
	}
	return s.store(ctx, file.id, speechDone, state.model(), lines, "")
}

func thousandths(at float64, of int) int {
	return min(1000, max(0, int(math.Round(at*1000/float64(of)))))
}

// sameFile finds the text of a file with the same content.
func (s *pictureTextService) sameFile(ctx context.Context, state pictureTextState, file *pictureTextFile) []pictureLine {
	if file.hash == "" || file.asked {
		return nil
	}
	var raw string
	var lines []pictureLine
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT t.lines FROM downloads d JOIN tgdl_picture_texts t ON t.download_id=d.id
		WHERE d.file_hash=? AND d.id<>? AND t.status=? AND t.model=? LIMIT 1`, file.hash, file.id, speechDone, state.model()).Scan(&raw)
	if err != nil || json.Unmarshal([]byte(raw), &lines) != nil {
		return nil
	}
	return lines
}

// openPicture decodes a picture the way it is looked at. What Go cannot read
// goes through ffmpeg.
func openPicture(ctx context.Context, path, ffmpeg string) (image.Image, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the library
	if err != nil {
		return nil, errSpeechMissing
	}
	defer f.Close()
	size, format, err := image.DecodeConfig(f)
	if err == nil {
		if float64(size.Width)*float64(size.Height) > pictureMost {
			return nil, errors.New("the picture is too large")
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		img, _, err := image.Decode(bufio.NewReader(f))
		if err != nil {
			return nil, err
		}
		if format == "jpeg" {
			head := make([]byte, 1<<17)
			n, _ := f.ReadAt(head, 0)
			img = upright(img, exifTurn(head[:n]))
		}
		return img, nil
	}
	if ffmpeg == "" {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-nostdin", "-i", path, "-frames:v", "1", "-vf", "scale=w='min(4000,iw)':h=-2", "-c:v", "bmp", "-pix_fmt", "bgr24", "-f", "image2pipe", "pipe:1") // #nosec G204 -- the operator's ffmpeg, a path as one argument
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := seekbar.RunLowPriority(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("ffmpeg: %s", truncateRunes(strings.TrimSpace(problem.String()), 300))
	}
	img, _, err := image.Decode(&out)
	return img, err
}

// exifTurn is the orientation a camera wrote into a JPEG, 1 when it did not.
func exifTurn(head []byte) int {
	at := bytes.Index(head, []byte("Exif\x00\x00"))
	if at < 0 || len(head) < at+14 {
		return 1
	}
	tiff := head[at+6:]
	var order binary.ByteOrder = binary.LittleEndian
	if tiff[0] == 'M' {
		order = binary.BigEndian
	}
	from := int(order.Uint32(tiff[4:]))
	if from < 8 || from+2 > len(tiff) {
		return 1
	}
	for i := range int(order.Uint16(tiff[from:])) {
		entry := from + 2 + 12*i
		if entry+12 > len(tiff) {
			break
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if v := int(order.Uint16(tiff[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

// upright turns and mirrors a picture as its orientation says.
func upright(img image.Image, turn int) image.Image {
	if turn == 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if turn >= 5 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			from := [9][2]int{{}, {}, {w - 1 - x, y}, {w - 1 - x, h - 1 - y}, {x, h - 1 - y}, {y, x}, {y, h - 1 - x}, {w - 1 - y, h - 1 - x}, {w - 1 - y, x}}[turn]
			out.Set(x, y, img.At(b.Min.X+from[0], b.Min.Y+from[1]))
		}
	}
	return out
}

func (s *pictureTextService) store(ctx context.Context, id int64, status, model string, lines []pictureLine, problem string) error {
	if lines == nil {
		lines = []pictureLine{}
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	var text, folded []string
	for _, line := range lines {
		for _, t := range []string{line.Text, line.also} {
			if t != "" {
				text, folded = append(text, t), append(folded, ocr.Fold(t))
			}
		}
	}
	// The date of the message where it is known, as for transcripts. No row
	// when the file was deleted meanwhile.
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_picture_texts(download_id,status,date,text,folded,lines,model,error,updated_at)
		SELECT d.id,?,COALESCE((SELECT m.date FROM tgdl_chat_messages m WHERE m.group_id=d.group_id AND m.message_id=d.message_id AND m.date>0),NULLIF(d.posted_at,0),CAST(strftime('%s',d.created_at) AS INTEGER),0),?,?,?,?,?,?
		FROM downloads d WHERE d.id=?
		ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,date=excluded.date,text=excluded.text,folded=excluded.folded,lines=excluded.lines,model=excluded.model,error=excluded.error,updated_at=excluded.updated_at`,
		status, strings.Join(text, "\n"), strings.Join(folded, "\n"), string(raw), model, truncateRunes(problem, 500), time.Now().UnixMilli(), id)
	if err == nil {
		s.app.hub.Broadcast(ws.Event{Type: "picture_text", Flat: true, Payload: map[string]any{"downloadId": id, "status": status}, Roles: []string{"admin"}})
		poke(s.app.automations.wake)
	}
	return err
}

func (s *pictureTextService) progress(id int64, percent int) {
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
func (s *pictureTextService) publish(now bool) {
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
	s.app.hub.Broadcast(ws.Event{Type: "picture_text_status", Flat: true, Payload: payload, Roles: []string{"admin"}})
}

// stopLocked ends the file in work; the worker goes on with what the
// settings say now.
func (s *pictureTextService) stopLocked() {
	if s.current != nil {
		s.current.cancel()
	}
	if s.stop != nil {
		s.stop()
	}
	s.waits, s.retryAt = 0, time.Time{}
	s.poke()
}

func (s *pictureTextService) logf(format string, args ...any) {
	if s.app.output != nil {
		fmt.Fprintf(s.app.output, "Text in pictures: "+format+"\n", args...)
	}
}
