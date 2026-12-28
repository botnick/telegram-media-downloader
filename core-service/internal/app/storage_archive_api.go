package app

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// archiveJobState runs one archive job (move, restore or scan) at a time
// and keeps its progress for the dashboard.
type archiveJobState struct {
	mu     sync.Mutex
	status archiveJobStatus
	stop   context.CancelFunc
	ended  chan struct{} // closed when the running job is over
}

// wait until the running job is over.
func (s *archiveJobState) wait() {
	s.mu.Lock()
	ended := s.ended
	s.mu.Unlock()
	if ended != nil {
		<-ended
	}
}

type archiveJobStatus struct {
	Kind       string   `json:"kind,omitempty"` // move | restore | scan | auto
	Running    bool     `json:"running"`
	LocationID string   `json:"locationId,omitempty"`
	Total      int      `json:"total"`
	Done       int      `json:"done"`
	Skipped    int      `json:"skipped"`
	Failed     int      `json:"failed"`
	Errors     []string `json:"errors,omitempty"`
	Error      string   `json:"error,omitempty"`
	StartedAt  int64    `json:"startedAt,omitempty"`
	FinishedAt int64    `json:"finishedAt,omitempty"`
}

func (s *archiveJobState) snapshot() archiveJobStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	out.Errors = append([]string(nil), s.status.Errors...)
	return out
}

func registerArchiveLocationRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/archive-locations", admin(a.handleArchiveLocations))
	mux.Handle("POST /api/archive-locations", admin(a.handleArchiveLocationAdd))
	mux.Handle("DELETE /api/archive-locations/{id}", admin(a.handleArchiveLocationRemove))
	mux.Handle("POST /api/archive-locations/{id}/move", admin(a.handleArchiveMove))
	mux.Handle("POST /api/archive-locations/{id}/scan", admin(a.handleArchiveScan))
	mux.Handle("POST /api/archived/restore", admin(a.handleArchiveRestore))
	mux.Handle("POST /api/archive-job/stop", admin(a.handleArchiveStop))
	mux.Handle("GET /api/archive-rules", admin(a.archiveRules.handleGet))
	mux.Handle("PUT /api/archive-rules", admin(a.archiveRules.handleSave))
	mux.Handle("POST /api/archive-rules/retry", admin(a.archiveRules.handleRetry))
}

func (a *App) handleArchiveLocations(w http.ResponseWriter, r *http.Request) {
	locations, err := a.archiveLocations(r.Context())
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(locations))
	for _, l := range locations {
		var files, bytes int64
		_ = a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*),COALESCE(SUM(file_size),0) FROM downloads WHERE archive_location=?`, l.ID).Scan(&files, &bytes)
		view := map[string]any{"id": l.ID, "name": l.Name, "path": l.Path, "createdAt": l.CreatedAt, "online": archiveLocationOnline(l), "files": files, "bytes": bytes}
		if view["online"] == true {
			if free, err := freeSpaceFor(l.Path); err == nil {
				view["free"] = free
			}
		}
		out = append(out, view)
	}
	writeJSON(w, 200, map[string]any{"locations": out, "job": a.archiveJobs.snapshot()})
}

func (a *App) handleArchiveLocationAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	l, err := a.addArchiveLocation(r.Context(), body.Name, body.Path)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"location": l})
}

func (a *App) handleArchiveLocationRemove(w http.ResponseWriter, r *http.Request) {
	if err := a.removeArchiveLocation(r.Context(), r.PathValue("id")); err != nil {
		status := 409
		if errors.Is(err, errArchiveLocationUnknown) {
			status = 404
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// archiveSelection reads {"ids":[…]} or {"groupId":"…"} into entry IDs.
type archiveSelection struct {
	IDs     []int64 `json:"ids"`
	GroupID string  `json:"groupId"`
}

func (a *App) selectionIDs(ctx context.Context, sel archiveSelection, archived bool) ([]int64, error) {
	if len(sel.IDs) > 100000 {
		return nil, errors.New("too many files in one request")
	}
	if len(sel.IDs) > 0 {
		return sel.IDs, nil
	}
	group := strings.TrimSpace(sel.GroupID)
	if group == "" {
		return nil, errors.New("choose files or a chat")
	}
	where := `group_id=? AND file_path IS NOT NULL AND file_path<>'' AND archive_location IS NULL`
	if archived {
		where = `group_id=? AND archive_location IS NOT NULL`
	}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id FROM downloads WHERE `+where+` ORDER BY id`, group)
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

// startArchiveJob runs fn in the background unless a job is running. One
// that runs by itself makes way for somebody's own; it goes on later.
func (a *App) startArchiveJob(kind, locationID string, total int, fn func(ctx context.Context, step func(err error))) bool {
	a.archiveJobs.mu.Lock()
	for kind != "auto" && a.archiveJobs.status.Running && a.archiveJobs.status.Kind == "auto" {
		a.archiveJobs.stop()
		a.archiveJobs.mu.Unlock()
		a.archiveJobs.wait()
		a.archiveJobs.mu.Lock()
	}
	if a.archiveJobs.status.Running {
		a.archiveJobs.mu.Unlock()
		return false
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	a.archiveJobs.stop, a.archiveJobs.ended = stop, ended
	a.archiveJobs.status = archiveJobStatus{Kind: kind, Running: true, LocationID: locationID, Total: total, StartedAt: time.Now().Unix()}
	a.archiveJobs.mu.Unlock()
	a.broadcastArchiveJob()
	go func() {
		defer close(ended)
		defer stop()
		last := time.Now()
		step := func(err error) {
			a.archiveJobs.mu.Lock()
			var skip errArchiveSkip
			switch {
			case err == nil:
				a.archiveJobs.status.Done++
			case errors.As(err, &skip):
				a.archiveJobs.status.Skipped++
			default:
				a.archiveJobs.status.Failed++
			}
			if err != nil && len(a.archiveJobs.status.Errors) < 20 {
				a.archiveJobs.status.Errors = append(a.archiveJobs.status.Errors, err.Error())
			}
			a.archiveJobs.mu.Unlock()
			if time.Since(last) > 500*time.Millisecond {
				last = time.Now()
				a.broadcastArchiveJob()
			}
		}
		fn(ctx, step)
		ctx := context.WithoutCancel(ctx)
		// Originals queued for deletion are removed now that their entries
		// point at the archive.
		if err := a.drainFileCleanup(ctx); err != nil && a.output != nil {
			a.logf("archive: file cleanup: %v", err)
		}
		a.archiveJobs.mu.Lock()
		a.archiveJobs.status.Running = false
		a.archiveJobs.status.FinishedAt = time.Now().Unix()
		finished := a.archiveJobs.status
		a.archiveJobs.mu.Unlock()
		var bytes int64
		if locationID != "" && finished.Done > 0 {
			_ = a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(file_size),0) FROM downloads WHERE archive_location=? AND archived_at>=?`, locationID, finished.StartedAt).Scan(&bytes)
		}
		if err := a.noteArchiveRun(ctx, finished, bytes); err != nil {
			a.logf("archive: %v", err)
		}
		a.broadcastArchiveJob()
		a.broadcastStatsUpdate(ctx)
	}()
	return true
}

func (a *App) broadcastArchiveJob() {
	a.hub.Broadcast(ws.Event{Type: "archive_job", Flat: true, Payload: map[string]any{"job": a.archiveJobs.snapshot()}})
}

func (a *App) handleArchiveMove(w http.ResponseWriter, r *http.Request) {
	l, err := a.archiveLocation(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, 404, err.Error())
		return
	}
	if !archiveLocationOnline(l) {
		writeJSONError(w, 409, errArchiveLocationOffline.Error())
		return
	}
	var sel archiveSelection
	if err := decodeBody(w, r, &sel); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	ids, err := a.selectionIDs(r.Context(), sel, false)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	ok := a.startArchiveJob("move", l.ID, len(ids), func(ctx context.Context, step func(error)) {
		root, err := os.OpenRoot(l.Path)
		if err != nil {
			a.failArchiveJob(err)
			return
		}
		defer root.Close()
		for i, id := range ids {
			if !archiveLocationOnline(l) {
				a.failArchiveJob(errArchiveLocationOffline)
				return
			}
			err := a.archiveOne(ctx, l, root, id)
			if ctx.Err() != nil {
				a.failArchiveJob(errArchiveStopped)
				return
			}
			step(err)
			if (i+1)%archiveBatch == 0 { // room for what is downloaded meanwhile
				if err := a.drainFileCleanup(ctx); err != nil {
					a.logf("archive: file cleanup: %v", err)
				}
			}
		}
	})
	if !ok {
		writeJSONError(w, 409, "Another archive job is running")
		return
	}
	writeJSON(w, 202, map[string]any{"job": a.archiveJobs.snapshot()})
}

func (a *App) handleArchiveRestore(w http.ResponseWriter, r *http.Request) {
	var sel archiveSelection
	if err := decodeBody(w, r, &sel); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	ids, err := a.selectionIDs(r.Context(), sel, true)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	ok := a.startArchiveJob("restore", "", len(ids), func(ctx context.Context, step func(error)) {
		if err := os.MkdirAll(a.downloadsDir, 0o755); err != nil {
			a.failArchiveJob(err)
			return
		}
		root, err := os.OpenRoot(a.downloadsDir)
		if err != nil {
			a.failArchiveJob(err)
			return
		}
		defer root.Close()
		for _, id := range ids {
			err := a.restoreOne(ctx, root, id)
			if ctx.Err() != nil {
				a.failArchiveJob(errArchiveStopped)
				return
			}
			step(err)
		}
	})
	if !ok {
		writeJSONError(w, 409, "Another archive job is running")
		return
	}
	writeJSON(w, 202, map[string]any{"job": a.archiveJobs.snapshot()})
}

// handleArchiveScan matches files moved into a location by hand: a file at
// the same relative path as a local entry whose file is gone, with the same
// size, makes that entry archived.
func (a *App) handleArchiveScan(w http.ResponseWriter, r *http.Request) {
	l, err := a.archiveLocation(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, 404, err.Error())
		return
	}
	if !archiveLocationOnline(l) {
		writeJSONError(w, 409, errArchiveLocationOffline.Error())
		return
	}
	ok := a.startArchiveJob("scan", l.ID, 0, func(ctx context.Context, step func(error)) {
		err := filepath.WalkDir(l.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			name := d.Name()
			if name == archiveMarkerName || strings.HasPrefix(name, ".tgdl-part-") {
				return nil
			}
			rel, err := filepath.Rel(l.Path, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			info, err := d.Info()
			if err != nil {
				return nil
			}
			matched, err := a.adoptArchivedFile(ctx, l, rel, info.Size())
			if err != nil {
				step(err)
			} else if matched {
				step(nil)
			}
			return nil
		})
		if err != nil {
			a.failArchiveJob(err)
		}
	})
	if !ok {
		writeJSONError(w, 409, "Another archive job is running")
		return
	}
	writeJSON(w, 202, map[string]any{"job": a.archiveJobs.snapshot()})
}

// adoptArchivedFile marks the local entry for rel as archived in l when its
// file is no longer in the downloads folder and the sizes match.
func (a *App) adoptArchivedFile(ctx context.Context, l ArchiveLocation, rel string, size int64) (bool, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id,file_path,COALESCE(file_size,0) FROM downloads
		WHERE archive_location IS NULL AND file_path IS NOT NULL AND (REPLACE(file_path,char(92),'/')=? OR REPLACE(file_path,char(92),'/')=?)`, rel, "data/downloads/"+rel)
	if err != nil {
		return false, err
	}
	type candidate struct {
		id     int64
		stored string
		size   int64
	}
	var found []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.stored, &c.size); err != nil {
			rows.Close()
			return false, err
		}
		found = append(found, c)
	}
	rows.Close()
	adopted := false
	for _, c := range found {
		if c.size > 0 && c.size != size {
			continue
		}
		if f, err := openMedia(a.downloadsDir, rel); err == nil {
			f.Close()
			continue // still local: not moved
		}
		res, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET file_path=NULL, archive_location=?, archive_path=?, archived_at=? WHERE id=? AND file_path=? AND archive_location IS NULL`,
			l.ID, rel, time.Now().Unix(), c.id, c.stored)
		if err != nil {
			return adopted, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			adopted = true
		}
	}
	return adopted, nil
}

var errArchiveStopped = errors.New("stopped")

// handleArchiveStop ends the running job; what was copied of the file in work
// is thrown away, the original stays.
func (a *App) handleArchiveStop(w http.ResponseWriter, _ *http.Request) {
	a.archiveJobs.mu.Lock()
	if a.archiveJobs.status.Running {
		a.archiveJobs.stop()
	}
	a.archiveJobs.mu.Unlock()
	writeJSON(w, 200, map[string]any{"job": a.archiveJobs.snapshot()})
}

func (a *App) failArchiveJob(err error) {
	a.archiveJobs.mu.Lock()
	a.archiveJobs.status.Error = err.Error()
	a.archiveJobs.mu.Unlock()
}
