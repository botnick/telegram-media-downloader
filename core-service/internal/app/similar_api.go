package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/looks"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	_ "golang.org/x/image/webp"
)

// Look-alikes: the same photo or video saved more than once in another size,
// format or quality. A scan fingerprints the files that have none yet; the
// groups are worked out from the fingerprints whenever they are asked for.

const (
	similarTypes   = `('photo','image','gif','video')`
	similarMaxSets = 300
)

var errNoFFmpeg = errors.New("ffmpeg was not found")

type similarState struct {
	Running    bool   `json:"running"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Skipped    int    `json:"skipped"` // files with nothing to compare
	FinishedAt int64  `json:"finishedAt"`
	Error      string `json:"error,omitempty"`
}

type similarScan struct {
	mu     sync.Mutex
	state  similarState
	cancel context.CancelFunc
	sent   time.Time
}

func registerSimilarRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/maintenance/similar", a.requireAdmin(http.HandlerFunc(a.handleSimilarStatus)))
	mux.Handle("GET /api/maintenance/similar/sets", a.requireAdmin(http.HandlerFunc(a.handleSimilarSets)))
	mux.Handle("POST /api/maintenance/similar/scan", a.requireAdmin(http.HandlerFunc(a.handleSimilarScan)))
	mux.Handle("POST /api/maintenance/similar/scan/stop", a.requireAdmin(http.HandlerFunc(a.handleSimilarStop)))
	mux.Handle("POST /api/maintenance/similar/keep", a.requireAdmin(http.HandlerFunc(a.handleSimilarKeep)))
	mux.Handle("POST /api/maintenance/similar/apart", a.requireAdmin(http.HandlerFunc(a.handleSimilarApart)))
}

func (a *App) handleSimilarStatus(w http.ResponseWriter, r *http.Request) {
	var files, left int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(SUM(l.download_id IS NULL),0) FROM downloads d
		LEFT JOIN tgdl_looks l ON l.download_id=d.id WHERE d.file_type IN `+similarTypes+` AND d.file_path<>''`).Scan(&files, &left); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	a.similar.mu.Lock()
	state := a.similar.state
	a.similar.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"scan": state, "files": files, "left": left})
}

func (a *App) handleSimilarScan(w http.ResponseWriter, _ *http.Request) {
	s := &a.similar
	s.mu.Lock()
	if s.state.Running {
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"started": false, "alreadyRunning": true})
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	s.state, s.cancel = similarState{Running: true}, cancel
	s.mu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		a.finishSimilar(a.runSimilarScan(ctx))
	}) {
		cancel()
		a.finishSimilar(nil)
		writeJSONError(w, http.StatusServiceUnavailable, "server is stopping")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"started": true})
}

func (a *App) handleSimilarStop(w http.ResponseWriter, _ *http.Request) {
	a.similar.mu.Lock()
	running := a.similar.state.Running
	if running && a.similar.cancel != nil {
		a.similar.cancel()
	}
	a.similar.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"stopped": running})
}

func (a *App) finishSimilar(err error) {
	a.similar.mu.Lock()
	s := &a.similar.state
	s.Running, s.FinishedAt = false, time.Now().UnixMilli()
	if err != nil && !errors.Is(err, context.Canceled) {
		s.Error = err.Error()
		a.logf("look-alike scan: %v", err)
	}
	state := *s
	a.similar.cancel = nil
	a.similar.mu.Unlock()
	a.hub.Broadcast(ws.Event{Type: "similar_done", Flat: true, Payload: state})
}

func (a *App) updateSimilar(change func(*similarState)) {
	a.similar.mu.Lock()
	change(&a.similar.state)
	state := a.similar.state
	send := time.Since(a.similar.sent) >= 500*time.Millisecond
	if send {
		a.similar.sent = time.Now()
	}
	a.similar.mu.Unlock()
	if send {
		a.hub.Broadcast(ws.Event{Type: "similar_progress", Flat: true, Payload: state})
	}
}

type similarFile struct {
	id            int64
	path, kind    string
	width, height int
	durationMs    int64
}

func (a *App) runSimilarScan(ctx context.Context) error {
	if seekbar.FFmpegPath() == "" {
		return errNoFFmpeg
	}
	// Rows that share one file need one look. Photos go first: they are quick.
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT MIN(d.id), d.file_path, d.file_type, COALESCE(d.media_width,0), COALESCE(d.media_height,0), COALESCE(d.media_duration_ms,0)
		FROM downloads d LEFT JOIN tgdl_looks l ON l.download_id=d.id
		WHERE l.download_id IS NULL AND d.file_type IN `+similarTypes+` AND d.file_path<>'' GROUP BY d.file_path
		ORDER BY d.file_type IN ('gif','video'), 1`)
	if err != nil {
		return err
	}
	var files []similarFile
	for rows.Next() {
		var f similarFile
		if err := rows.Scan(&f.id, &f.path, &f.kind, &f.width, &f.height, &f.durationMs); err != nil {
			rows.Close()
			return err
		}
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	a.updateSimilar(func(s *similarState) { s.Total = len(files) })
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	work := make(chan similarFile)
	var wg sync.WaitGroup
	for range max(1, min(runtime.NumCPU()/2, 4)) {
		wg.Go(func() {
			for f := range work {
				skipped, err := a.lookAt(ctx, f)
				if err != nil {
					stop(err)
					return
				}
				a.updateSimilar(func(s *similarState) {
					s.Done++
					if skipped {
						s.Skipped++
					}
				})
			}
		})
	}
feed:
	for _, f := range files {
		select {
		case work <- f:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	return context.Cause(ctx)
}

// lookAt fingerprints one file for every row that has it. A file that is not
// there now is left for the next scan; one with nothing to compare is not
// tried again. Only what stops the whole scan is returned.
func (a *App) lookAt(ctx context.Context, f similarFile) (skipped bool, err error) {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(ctx); err != nil {
		return false, err
	}
	media, err := openMedia(a.downloadsDir, f.path)
	if err != nil {
		return true, nil
	}
	media.Close()
	source := filepath.Join(a.downloadsDir, filepath.FromSlash(strings.ReplaceAll(f.path, "\\", "/")))
	var prints []looks.Print
	if f.kind == "video" || f.kind == "gif" {
		prints, err = lookAtVideo(ctx, source, &f)
	} else {
		prints, err = a.lookAtPhoto(ctx, source, &f)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil && !errors.Is(err, looks.ErrNoPicture) {
		return true, nil
	}
	var stored []byte
	for _, p := range prints {
		stored = p.Append(stored)
	}
	_, err = a.db.Writer.ExecContext(ctx, `INSERT OR REPLACE INTO tgdl_looks(download_id,prints,width,height,duration_ms) SELECT id,?,?,?,? FROM downloads WHERE file_path=?`,
		stored, f.width, f.height, f.durationMs, f.path)
	return stored == nil, err
}

// lookAtPhoto reads the thumbnail the library shows, making it if needed.
func (a *App) lookAtPhoto(ctx context.Context, source string, f *similarFile) ([]looks.Print, error) {
	thumb := thumbCachePath(filepath.Join(a.dataDir, "thumbs"), f.id)
	if !thumbFileNonEmpty(thumb) {
		a.buildOneThumb(ctx, thumbRow{id: f.id, path: f.path, type_: f.kind})
	}
	t, err := os.Open(thumb)
	if err != nil {
		return nil, looks.ErrNoPicture
	}
	defer t.Close()
	img, _, err := image.Decode(t)
	if err != nil {
		return nil, looks.ErrNoPicture
	}
	// Telegram's numbers are about the photo it sent; the file itself is
	// right for imported ones too.
	if original, err := os.Open(source); err == nil {
		if c, _, err := image.DecodeConfig(original); err == nil {
			f.width, f.height = c.Width, c.Height
		} else if w, h, _, err := probePicture(ctx, source); err == nil {
			f.width, f.height = w, h
		}
		original.Close()
	}
	p, ok := looks.FromImage(img)
	if !ok {
		return nil, looks.ErrNoPicture
	}
	return []looks.Print{p}, nil
}

func lookAtVideo(ctx context.Context, source string, f *similarFile) ([]looks.Print, error) {
	if w, h, ms, err := probePicture(ctx, source); err == nil {
		f.width, f.height = w, h
		if ms > 0 {
			f.durationMs = ms
		}
	}
	if f.durationMs <= 0 {
		seconds, err := seekbar.ProbeDuration(ctx, source)
		if err != nil {
			return nil, looks.ErrNoPicture
		}
		f.durationMs = int64(seconds * 1000)
	}
	return looks.Video(ctx, seekbar.FFmpegPath(), source, f.durationMs, seekbar.RunLowPriority)
}

// probePicture reads a file's size on screen and length with ffprobe.
func probePicture(ctx context.Context, source string) (width, height int, durationMs int64, err error) {
	bin := seekbar.FFprobePath()
	if bin == "" {
		return 0, 0, 0, exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height:stream_side_data=rotation:format=duration", "-of", "json", source).Output()
	if err != nil {
		return 0, 0, 0, err
	}
	var probe struct {
		Streams []struct {
			Width, Height int
			SideData      []struct{ Rotation float64 } `json:"side_data_list"`
		}
		Format struct{ Duration string }
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return 0, 0, 0, err
	}
	if len(probe.Streams) == 0 {
		return 0, 0, 0, looks.ErrNoPicture
	}
	s := probe.Streams[0]
	for _, side := range s.SideData {
		if int(side.Rotation)%180 != 0 {
			s.Width, s.Height = s.Height, s.Width
			break
		}
	}
	seconds, _ := strconv.ParseFloat(probe.Format.Duration, 64)
	return s.Width, s.Height, int64(seconds * 1000), nil
}

// similarGroups works out the groups from the stored fingerprints.
func (a *App) similarGroups(ctx context.Context, limit looks.Limit) ([][]looks.Item, error) {
	apart := map[[2]int64]bool{}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT a,b FROM tgdl_looks_apart`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pair [2]int64
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		apart[pair] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = a.db.Reader.QueryContext(ctx, `SELECT MIN(d.id), d.file_type IN ('gif','video'), l.prints, COALESCE(l.width,0), COALESCE(l.height,0), COALESCE(l.duration_ms,0), COALESCE(d.file_size,0)
		FROM tgdl_looks l JOIN downloads d ON d.id=l.download_id WHERE l.prints IS NOT NULL AND d.file_path<>'' GROUP BY d.file_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []looks.Item
	for rows.Next() {
		var it looks.Item
		var prints []byte
		if err := rows.Scan(&it.ID, &it.Video, &prints, &it.Width, &it.Height, &it.DurationMs, &it.Size); err != nil {
			return nil, err
		}
		it.Prints = looks.Prints(prints)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return looks.Group(items, limit, apart), nil
}

func (a *App) handleSimilarSets(w http.ResponseWriter, r *http.Request) {
	limit := looks.Same
	if r.URL.Query().Get("near") == "1" {
		limit = looks.Near
	}
	groups, err := a.similarGroups(r.Context(), limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	frees := func(group []looks.Item) (n int64) {
		for _, it := range group[1:] {
			n += it.Size
		}
		return n
	}
	slices.SortStableFunc(groups, func(x, y []looks.Item) int { return int(max(-1, min(1, frees(y)-frees(x)))) })
	sets, count, extra, total := []any{}, 0, 0, int64(0)
	for _, group := range groups {
		var files []map[string]any
		identical := true
		if len(sets) < similarMaxSets {
			if files, identical, err = a.similarFiles(r.Context(), group); err != nil {
				writeJSONError(w, http.StatusInternalServerError, "database query failed")
				return
			}
			// Copies that are the same to the byte are on the other list.
			if identical {
				continue
			}
			sets = append(sets, map[string]any{"files": files, "frees": frees(group)})
		}
		count++
		extra += len(group) - 1
		total += frees(group)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sets": sets, "count": count, "extra": extra, "frees": total})
}

func (a *App) similarFiles(ctx context.Context, group []looks.Item) (files []map[string]any, identical bool, err error) {
	identical = true
	var first string
	for i, it := range group {
		var groupID, groupName, name, path, kind, hash, caption, created sql.NullString
		var posted sql.NullInt64
		var pinned bool
		err := a.db.Reader.QueryRowContext(ctx, `SELECT group_id,group_name,file_name,file_path,file_type,file_hash,caption,CAST(created_at AS TEXT),posted_at,COALESCE(pinned,0) FROM downloads WHERE id=?`, it.ID).
			Scan(&groupID, &groupName, &name, &path, &kind, &hash, &caption, &created, &posted, &pinned)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if i == 0 {
			first = hash.String
		}
		identical = identical && first != "" && hash.String == first
		file := map[string]any{"id": it.ID, "groupId": groupID.String, "groupName": groupName.String, "fileName": name.String, "filePath": path.String, "fileType": kind.String,
			"fileSize": it.Size, "width": it.Width, "height": it.Height, "durationMs": it.DurationMs, "createdAt": created.String, "caption": caption.String, "pinned": pinned}
		if posted.Int64 > 0 {
			file["postedAt"] = posted.Int64 * 1000
		}
		files = append(files, file)
	}
	return files, identical || len(files) < 2, nil
}

// handleSimilarKeep deletes the other files of each group. The kept one takes
// over a pin, and the words of a deleted one when it has none itself.
func (a *App) handleSimilarKeep(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Groups []struct {
			Keep   int64   `json:"keep"`
			Remove []int64 `json:"remove"`
		} `json:"groups"`
	}
	if decodeBody(w, r, &body) != nil {
		return
	}
	removed := map[int64]bool{}
	for _, g := range body.Groups {
		for _, id := range g.Remove {
			removed[id] = true
		}
	}
	for _, g := range body.Groups {
		if removed[g.Keep] {
			writeJSONError(w, http.StatusBadRequest, "a file cannot be kept and deleted")
			return
		}
	}
	tx, err := a.db.Writer.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	defer tx.Rollback()
	var ids []int64
	for _, g := range body.Groups {
		var kept string
		if err := tx.QueryRowContext(r.Context(), `SELECT COALESCE(file_path,'') FROM downloads WHERE id=?`, g.Keep).Scan(&kept); err != nil {
			continue
		}
		// Nothing is deleted unless the file to keep is really there.
		f, err := openMedia(a.downloadsDir, kept)
		if err != nil {
			continue
		}
		info, err := f.Stat()
		f.Close()
		if err != nil || info.Size() == 0 {
			continue
		}
		for _, id := range g.Remove {
			rows, err := queryIDs(r.Context(), tx, `SELECT d.id FROM downloads d JOIN downloads x ON x.file_path=d.file_path WHERE x.id=? AND d.file_path<>'' AND d.file_path<>?`, id, kept)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "database query failed")
				return
			}
			for _, row := range rows {
				_, err := tx.ExecContext(r.Context(), `UPDATE downloads SET pinned=1 WHERE id=? AND COALESCE(pinned,0)=0 AND EXISTS(SELECT 1 FROM downloads WHERE id=? AND pinned=1)`, g.Keep, row)
				if err == nil {
					_, err = tx.ExecContext(r.Context(), `UPDATE downloads SET caption=(SELECT caption FROM downloads WHERE id=?) WHERE id=? AND COALESCE(caption,'')=''`, row, g.Keep)
				}
				if err == nil {
					_, err = tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO tgdl_album_files(album_id,download_id,added_at) SELECT album_id,?,added_at FROM tgdl_album_files WHERE download_id=?`, g.Keep, row)
				}
				if err != nil {
					writeJSONError(w, http.StatusInternalServerError, "database update failed")
					return
				}
			}
			ids = append(ids, rows...)
		}
	}
	if len(ids) == 0 {
		writeJSONError(w, http.StatusConflict, "the files to keep were not found")
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database update failed")
		return
	}
	if !a.startBulkDelete(ids, nil) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "A bulk delete is already running", "code": "ALREADY_RUNNING"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"started": true, "files": len(ids)})
}

// handleSimilarApart remembers that these files are not the same.
func (a *App) handleSimilarApart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if decodeBody(w, r, &body) != nil {
		return
	}
	if len(body.IDs) < 2 || len(body.IDs) > 200 {
		writeJSONError(w, http.StatusBadRequest, "2 to 200 ids required")
		return
	}
	tx, err := a.db.Writer.BeginTx(r.Context(), nil)
	if err == nil {
		defer tx.Rollback()
		for i, x := range body.IDs {
			for _, y := range body.IDs[:i] {
				if err == nil && x != y {
					_, err = tx.ExecContext(r.Context(), `INSERT OR IGNORE INTO tgdl_looks_apart(a,b) SELECT x.id,y.id FROM downloads x, downloads y WHERE x.id=? AND y.id=?`, min(x, y), max(x, y))
				}
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func queryIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
