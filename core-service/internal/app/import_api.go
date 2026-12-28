package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gotd/td/tg"
)

// Import an existing collection (#129): walk a folder, read the chat's
// history metadata (nothing is downloaded), match files to messages, let a
// person review, then register the files in the catalog so backfills do not
// download them again.

const (
	importMaxFiles    = 500000
	importListLimit   = 500
	importPagePause   = time.Second
	importModeCopy    = "copy"
	importModeMove    = "move"
	importModeInPlace = "in_place"
	importModeArchive = "archive"
)

type importJob struct {
	ID              string `json:"id"`
	GroupID         string `json:"groupId"`
	GroupName       string `json:"groupName"`
	Folder          string `json:"folder"`
	State           string `json:"state"` // scanning, ready, applying, done, error, cancelled
	Stage           string `json:"stage"` // files, history, match, apply
	FilesFound      int    `json:"filesFound"`
	MessagesScanned int    `json:"messagesScanned"`
	MediaFound      int    `json:"mediaFound"`
	Error           string `json:"error,omitempty"`
	StartedAt       int64  `json:"startedAt"`
	FinishedAt      int64  `json:"finishedAt,omitempty"`
	// Where the folder is: inside the downloads folder (in_place possible)
	// or inside an archive location (archive possible).
	InDownloads     bool   `json:"inDownloads"`
	ArchiveLocation string `json:"archiveLocation,omitempty"`
	ArchiveName     string `json:"archiveName,omitempty"`
	Applied         struct {
		Mode    string   `json:"mode,omitempty"`
		Total   int      `json:"total"`
		Done    int      `json:"done"`
		Skipped int      `json:"skipped"`
		Failed  int      `json:"failed"`
		Errors  []string `json:"errors,omitempty"`
	} `json:"applied"`

	downloadsRel string // folder relative to the downloads folder
	archiveRel   string // folder relative to the archive location
	files        []importFile
	media        []importMedia
	result       *importResult
}

type importState struct {
	mu        sync.Mutex
	job       *importJob
	cancel    context.CancelFunc
	broadcast time.Time
}

func registerImportRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/import", admin(a.handleImportStatus))
	mux.Handle("POST /api/import/scan", admin(a.handleImportScan))
	mux.Handle("POST /api/import/apply", admin(a.handleImportApply))
	mux.Handle("POST /api/import/cancel", admin(a.handleImportCancel))
	mux.Handle("DELETE /api/import", admin(a.handleImportClear))
}

func (j *importJob) running() bool {
	return j != nil && (j.State == "scanning" || j.State == "applying")
}

// snapshot copies the public fields; the caller holds the lock.
func (j *importJob) snapshot() map[string]any {
	if j == nil {
		return nil
	}
	c := *j
	c.Applied.Errors = append([]string(nil), j.Applied.Errors...)
	out := map[string]any{"job": c}
	if j.result != nil {
		out["counts"] = map[string]int{
			"matched": len(j.result.Matched), "review": len(j.result.Review), "unmatched": len(j.result.Unmatched),
			"missing": len(j.result.Missing), "already": len(j.result.Already),
		}
	}
	return out
}

func (a *App) importUpdate(fn func(j *importJob), force bool) {
	s := &a.imports
	s.mu.Lock()
	if s.job == nil {
		s.mu.Unlock()
		return
	}
	fn(s.job)
	now := time.Now()
	if !force && now.Sub(s.broadcast) < 500*time.Millisecond {
		s.mu.Unlock()
		return
	}
	s.broadcast = now
	payload := s.job.snapshot()
	s.mu.Unlock()
	a.hub.Broadcast(ws.Event{Type: "import_progress", Flat: true, Payload: payload})
}

func (a *App) handleImportStatus(w http.ResponseWriter, r *http.Request) {
	s := &a.imports
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.job
	if j == nil {
		writeJSON(w, 200, map[string]any{"job": nil})
		return
	}
	out := j.snapshot()
	if j.result != nil && !j.running() {
		out["lists"] = j.lists()
	}
	writeJSON(w, 200, out)
}

type importMediaView struct {
	MessageID int64  `json:"messageId"`
	Date      int    `json:"date"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
}

func (j *importJob) mediaView(id int64) importMediaView {
	for _, m := range j.media {
		if m.MessageID == id {
			return importMediaView{m.MessageID, m.Date, m.Name, m.Type, m.Size}
		}
	}
	return importMediaView{MessageID: id}
}

// lists returns the first entries of each group for the review screen.
func (j *importJob) lists() map[string]any {
	r := j.result
	matched := make([]map[string]any, 0)
	for _, p := range r.Matched[:min(len(r.Matched), importListLimit)] {
		matched = append(matched, map[string]any{"file": j.files[p.File], "method": p.Method, "message": j.mediaView(p.MessageID)})
	}
	review := make([]map[string]any, 0)
	for _, rv := range r.Review[:min(len(r.Review), importListLimit)] {
		cands := make([]importMediaView, 0, len(rv.Candidates))
		for _, id := range rv.Candidates {
			cands = append(cands, j.mediaView(id))
		}
		review = append(review, map[string]any{"file": j.files[rv.File], "method": rv.Method, "candidates": cands})
	}
	unmatched := make([]importFile, 0)
	for _, fi := range r.Unmatched[:min(len(r.Unmatched), importListLimit)] {
		unmatched = append(unmatched, j.files[fi])
	}
	missing := make([]importMediaView, 0)
	for _, mi := range r.Missing[:min(len(r.Missing), importListLimit)] {
		m := j.media[mi]
		missing = append(missing, importMediaView{m.MessageID, m.Date, m.Name, m.Type, m.Size})
	}
	already := make([]importFile, 0)
	for _, fi := range r.Already[:min(len(r.Already), importListLimit)] {
		already = append(already, j.files[fi])
	}
	return map[string]any{"matched": matched, "review": review, "unmatched": unmatched, "missing": missing, "already": already, "limit": importListLimit}
}

// importPlacement tells whether folder lies inside the downloads folder or
// an archive location; both paths are compared after resolving symlinks.
func (a *App) importPlacement(ctx context.Context, j *importJob) {
	real := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return p
	}
	inside := func(root, p string) (string, bool) {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", false
		}
		if rel == "." {
			rel = ""
		}
		return filepath.ToSlash(rel), true
	}
	folder := real(j.Folder)
	if rel, ok := inside(real(a.downloadsDir), folder); ok {
		j.InDownloads, j.downloadsRel = true, rel
	}
	locations, _ := a.archiveLocations(ctx)
	for _, l := range locations {
		if rel, ok := inside(real(l.Path), folder); ok {
			j.ArchiveLocation, j.ArchiveName, j.archiveRel = l.ID, l.Name, rel
			break
		}
	}
}

func (a *App) handleImportScan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GroupID string `json:"groupId"`
		Folder  string `json:"folder"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	body.GroupID = strings.TrimSpace(body.GroupID)
	folder := filepath.Clean(strings.TrimSpace(body.Folder))
	if body.GroupID == "" {
		writeJSONError(w, 400, "Pick the chat these files came from")
		return
	}
	if !filepath.IsAbs(folder) {
		writeJSONError(w, 400, "Enter the full path of the folder on the server")
		return
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		writeJSONError(w, 400, "Folder not found on the server")
		return
	}
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	group := configuredGroups(cfg)[body.GroupID]
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	j := &importJob{ID: fmt.Sprintf("%x", buf), GroupID: body.GroupID, Folder: folder, State: "scanning", Stage: "files", StartedAt: time.Now().UnixMilli()}
	if group != nil {
		j.GroupName = toString(group["name"])
	}
	a.importPlacement(r.Context(), j)
	accountID := ""
	if group != nil {
		accountID = toString(group["monitorAccount"])
	}
	s := &a.imports
	s.mu.Lock()
	if s.job.running() {
		s.mu.Unlock()
		writeJSONError(w, 409, "An import is already running")
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	s.job, s.cancel = j, cancel
	s.mu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		a.runImportScan(ctx, accountID)
	}) {
		cancel()
		a.importUpdate(func(j *importJob) { j.State, j.Error = "error", "Server is stopping" }, true)
		writeJSONError(w, 503, "Server is stopping")
		return
	}
	a.imports.mu.Lock()
	out := j.snapshot()
	a.imports.mu.Unlock()
	writeJSON(w, 202, out)
}

func (a *App) importFail(err error) {
	a.importUpdate(func(j *importJob) {
		j.FinishedAt = time.Now().UnixMilli()
		if errors.Is(err, context.Canceled) {
			j.State, j.Error = "cancelled", ""
			return
		}
		j.State, j.Error = "error", err.Error()
	}, true)
}

func (a *App) runImportScan(ctx context.Context, accountID string) {
	a.imports.mu.Lock()
	folder, groupID := a.imports.job.Folder, a.imports.job.GroupID
	a.imports.mu.Unlock()
	files, err := a.importWalk(ctx, folder)
	if err == nil {
		files, err = a.withoutInfoFiles(ctx, folder, files)
	}
	if err != nil {
		a.importFail(err)
		return
	}
	a.importUpdate(func(j *importJob) { j.files, j.FilesFound, j.Stage = files, len(files), "history" }, true)
	media, name, err := a.importHistory(ctx, accountID, groupID, func(scanned, found int) {
		a.importUpdate(func(j *importJob) { j.MessagesScanned, j.MediaFound = scanned, found }, false)
	})
	if err != nil {
		a.importFail(err)
		return
	}
	a.importUpdate(func(j *importJob) { j.Stage = "match" }, true)
	ownedNames, err := a.importMarkOwned(ctx, groupID, media)
	if err != nil {
		a.importFail(err)
		return
	}
	result := matchImport(files, media)
	importDropOwned(&result, files, ownedNames)
	a.importUpdate(func(j *importJob) {
		if j.GroupName == "" {
			j.GroupName = name
		}
		j.media, j.result = media, &result
		j.MediaFound = len(media)
		j.State, j.FinishedAt = "ready", time.Now().UnixMilli()
	}, true)
}

func (a *App) importWalk(ctx context.Context, folder string) ([]importFile, error) {
	files := make([]importFile, 0)
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == folder {
				return err
			}
			return nil // unreadable entries are skipped
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		name := d.Name()
		if p != folder && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || strings.HasSuffix(name, ".part") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(folder, p)
		if err != nil {
			return nil
		}
		if len(files) >= importMaxFiles {
			return fmt.Errorf("more than %d files: import one chat's folder at a time", importMaxFiles)
		}
		files = append(files, importFile{Rel: filepath.ToSlash(rel), Name: name, Size: info.Size()})
		if len(files)%500 == 0 {
			a.importUpdate(func(j *importJob) { j.FilesFound = len(files) }, false)
		}
		return nil
	})
	return files, err
}

// importHistory reads the whole history of the chat, metadata only.
func (a *App) importHistory(ctx context.Context, accountID, groupID string, progress func(scanned, found int)) ([]importMedia, string, error) {
	a.monitorOp.Lock()
	err := a.startTelegramEngine(ctx, false)
	var session *engine.MessageSession
	if err == nil {
		session, err = a.monitor.OpenHistory(ctx, accountID)
	}
	a.monitorOp.Unlock()
	if err != nil {
		return nil, "", err
	}
	defer session.Close()
	var dialog telegram.Dialog
	for {
		dialog, err = session.Resolve(groupID)
		if err == nil {
			break
		}
		if waited, waitErr := waitHistoryFlood(ctx, err); waitErr != nil {
			return nil, "", waitErr
		} else if !waited {
			return nil, "", err
		}
	}
	media := make([]importMedia, 0)
	scanned := 0
	offset := 0
	for {
		page, err := session.Page(dialog, telegram.HistoryRequest{OffsetID: offset, Limit: 100})
		if err != nil {
			if waited, waitErr := waitHistoryFlood(ctx, err); waitErr != nil {
				return nil, "", waitErr
			} else if waited {
				continue
			}
			return nil, "", err
		}
		lowest := 0
		for _, raw := range page.Messages {
			message, ok := raw.(*tg.Message)
			if !ok {
				if id := raw.GetID(); lowest == 0 || id < lowest {
					lowest = id
				}
				continue
			}
			scanned++
			if lowest == 0 || message.ID < lowest {
				lowest = message.ID
			}
			att, err := telegram.MessageAttachment(message)
			if err != nil {
				continue
			}
			media = append(media, importMedia{
				MessageID: int64(message.ID), Date: message.Date, Name: att.Name, Type: att.Type,
				Kind: att.Identity.Kind, MediaID: att.Identity.ID, Mime: att.Facts.Mime, Size: att.Identity.Size,
				TopicID: telegram.MessageTopicID(message),
			})
		}
		progress(scanned, len(media))
		if page.Done || lowest <= 1 || (offset != 0 && lowest >= offset) {
			break
		}
		offset = lowest
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(importPagePause):
		}
	}
	return media, dialog.Name, nil
}

// importMarkOwned flags messages that already have a file in the library.
func (a *App) importMarkOwned(ctx context.Context, groupID string, media []importMedia) (map[string]bool, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id,COALESCE(file_name,''),COALESCE(file_size,0) FROM downloads WHERE group_id=? AND status='completed' AND (archive_location IS NOT NULL OR (file_path IS NOT NULL AND file_path<>''))`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owned := map[int64]bool{}
	names := map[string]bool{}
	for rows.Next() {
		var id, size int64
		var name string
		if err := rows.Scan(&id, &name, &size); err != nil {
			return nil, err
		}
		owned[id] = true
		if name != "" {
			names[strings.ToLower(name)+"|"+strconv.FormatInt(size, 10)] = true
		}
	}
	for i := range media {
		media[i].Owned = owned[media[i].MessageID]
	}
	return names, rows.Err()
}

func (a *App) handleImportCancel(w http.ResponseWriter, _ *http.Request) {
	s := &a.imports
	s.mu.Lock()
	cancel := s.cancel
	running := s.job.running()
	s.mu.Unlock()
	if running && cancel != nil {
		cancel()
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *App) handleImportClear(w http.ResponseWriter, _ *http.Request) {
	s := &a.imports
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.running() {
		writeJSONError(w, 409, "Cancel the running import first")
		return
	}
	s.job, s.cancel = nil, nil
	writeJSON(w, 200, map[string]any{"ok": true})
}

type importChoice struct {
	File      string `json:"file"`
	MessageID int64  `json:"messageId"`
}

func (a *App) handleImportApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode    string         `json:"mode"`
		Matched bool           `json:"matched"` // register every confident match
		Skip    []string       `json:"skip"`    // confident matches to leave out
		Picks   []importChoice `json:"picks"`   // reviewed files and the message chosen for each
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	s := &a.imports
	s.mu.Lock()
	j := s.job
	switch {
	case j == nil || j.result == nil:
		s.mu.Unlock()
		writeJSONError(w, 409, "Scan a folder first")
		return
	case j.running():
		s.mu.Unlock()
		writeJSONError(w, 409, "An import is already running")
		return
	}
	switch body.Mode {
	case importModeCopy, importModeMove:
	case importModeInPlace:
		if !j.InDownloads {
			s.mu.Unlock()
			writeJSONError(w, 400, "Keeping files in place needs a folder inside the downloads folder")
			return
		}
	case importModeArchive:
		if j.ArchiveLocation == "" {
			s.mu.Unlock()
			writeJSONError(w, 400, "Registering at an archive location needs a folder inside one")
			return
		}
	default:
		s.mu.Unlock()
		writeJSONError(w, 400, "Unknown mode")
		return
	}
	byRel := map[string]int{}
	for i, f := range j.files {
		byRel[f.Rel] = i
	}
	reviewed := map[int]map[int64]bool{}
	for _, rv := range j.result.Review {
		set := map[int64]bool{}
		for _, id := range rv.Candidates {
			set[id] = true
		}
		reviewed[rv.File] = set
	}
	skip := map[string]bool{}
	for _, rel := range body.Skip {
		skip[rel] = true
	}
	var pairs []importPair
	used := map[int64]bool{}
	if body.Matched {
		for _, p := range j.result.Matched {
			if !skip[j.files[p.File].Rel] {
				pairs = append(pairs, p)
				used[p.MessageID] = true
			}
		}
	}
	for _, pick := range body.Picks {
		fi, ok := byRel[pick.File]
		if !ok || !reviewed[fi][pick.MessageID] {
			s.mu.Unlock()
			writeJSONError(w, 400, "A reviewed choice does not belong to this scan: "+pick.File)
			return
		}
		if used[pick.MessageID] {
			s.mu.Unlock()
			writeJSONError(w, 400, fmt.Sprintf("Message %d was chosen for two files", pick.MessageID))
			return
		}
		used[pick.MessageID] = true
		pairs = append(pairs, importPair{File: fi, MessageID: pick.MessageID, Method: "reviewed"})
	}
	if len(pairs) == 0 {
		s.mu.Unlock()
		writeJSONError(w, 400, "Nothing selected to import")
		return
	}
	j.State, j.Stage, j.FinishedAt, j.Error = "applying", "apply", 0, ""
	j.Applied.Mode, j.Applied.Total, j.Applied.Done, j.Applied.Skipped, j.Applied.Failed, j.Applied.Errors = body.Mode, len(pairs), 0, 0, 0, nil
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	s.cancel = cancel
	out := j.snapshot()
	s.mu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		a.runImportApply(ctx, body.Mode, pairs)
	}) {
		cancel()
		a.importFail(errors.New("Server is stopping"))
		writeJSONError(w, 503, "Server is stopping")
		return
	}
	writeJSON(w, 202, out)
}

var errImportSkip = errors.New("already in the library")

func (a *App) runImportApply(ctx context.Context, mode string, pairs []importPair) {
	a.imports.mu.Lock()
	j := a.imports.job
	files, folder, groupID, groupName := j.files, j.Folder, j.GroupID, j.GroupName
	downloadsRel, archiveRel, archiveID := j.downloadsRel, j.archiveRel, j.ArchiveLocation
	mediaByID := make(map[int64]importMedia, len(j.media))
	for _, m := range j.media {
		mediaByID[m.MessageID] = m
	}
	a.imports.mu.Unlock()
	root, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		if mkErr := os.MkdirAll(a.downloadsDir, 0o755); mkErr == nil {
			root, err = os.OpenRoot(a.downloadsDir)
		}
	}
	if err != nil {
		a.importFail(err)
		return
	}
	defer root.Close()
	for _, p := range pairs {
		if ctx.Err() != nil {
			a.importFail(ctx.Err())
			return
		}
		f, m := files[p.File], mediaByID[p.MessageID]
		err := a.importOne(ctx, root, mode, folder, downloadsRel, archiveRel, archiveID, groupID, groupName, f, m)
		a.importUpdate(func(j *importJob) {
			switch {
			case err == nil:
				j.Applied.Done++
			case errors.Is(err, errImportSkip):
				j.Applied.Skipped++
			default:
				j.Applied.Failed++
				if len(j.Applied.Errors) < 20 {
					j.Applied.Errors = append(j.Applied.Errors, f.Rel+": "+err.Error())
				}
			}
		}, false)
	}
	a.broadcastStatsUpdate(ctx)
	a.importUpdate(func(j *importJob) {
		j.State, j.FinishedAt = "done", time.Now().UnixMilli()
		// Registered files leave the matched list, so a second apply does
		// not see them again; the rest stays for another try.
		if j.result != nil {
			done := map[int64]bool{}
			for _, p := range pairs {
				done[p.MessageID] = true
			}
			kept := j.result.Matched[:0]
			for _, p := range j.result.Matched {
				if !done[p.MessageID] {
					kept = append(kept, p)
				}
			}
			j.result.Matched = kept
			review := j.result.Review[:0]
			for _, rv := range j.result.Review {
				picked := false
				for _, p := range pairs {
					if p.File == rv.File {
						picked = true
						break
					}
				}
				if !picked {
					review = append(review, rv)
				}
			}
			j.result.Review = review
		}
	}, true)
}

// importOne places one file and records it in the catalog.
func (a *App) importOne(ctx context.Context, root *os.Root, mode, folder, downloadsRel, archiveRel, archiveID string, groupID, groupName string, f importFile, m importMedia) error {
	if m.MessageID == 0 {
		return errors.New("message not found in the scan")
	}
	var existingID int64
	var status string
	var filePath sql.NullString
	var archived sql.NullInt64
	err := a.db.Reader.QueryRowContext(ctx, `SELECT id,COALESCE(status,''),file_path,archive_location FROM downloads WHERE group_id=? AND message_id=?`, groupID, m.MessageID).Scan(&existingID, &status, &filePath, &archived)
	switch {
	case err == nil:
		if status == "completed" && (archived.Valid || (filePath.Valid && filePath.String != "" && a.catalogFileExists(filePath.String))) {
			return errImportSkip
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	srcPath := filepath.Join(folder, filepath.FromSlash(f.Rel))
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if info.Size() != f.Size || info.Size() != m.Size {
		return errors.New("the file changed since the scan")
	}
	var rel, sum string
	settle := func(bool) {}
	var archivePath any
	var archiveLoc any
	var archivedAt any
	switch mode {
	case importModeInPlace:
		rel = path.Join(downloadsRel, f.Rel)
		sum, err = fileSHA256(ctx, src)
	case importModeArchive:
		archivePath, archiveLoc, archivedAt = path.Join(archiveRel, f.Rel), archiveID, time.Now().Unix()
		sum, err = fileSHA256(ctx, src)
	default:
		rel, sum, settle, err = importPlace(ctx, root, src, srcPath, a.downloadsDir, download.ImportPath(groupName, groupID, m.Type, f.Name), m.MessageID, mode == importModeMove)
	}
	if err != nil {
		return err
	}
	// The file is in its place now: whoever cancels, it gets its row, and
	// without one it goes back.
	ctx = context.WithoutCancel(ctx)
	kept := false
	defer func() {
		_ = src.Close() // Windows does not move or delete an open file
		settle(kept)
	}()
	var storedPath any
	name := path.Base(f.Rel)
	if rel != "" {
		storedPath = rel
		name = path.Base(rel)
	}
	var topic, telegramSize any
	if m.MediaID != "" {
		telegramSize = m.Size
	}
	if m.TopicID > 0 {
		topic = m.TopicID
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO downloads(group_id,group_name,message_id,file_name,file_size,file_type,file_path,status,file_hash,
		telegram_media_kind,telegram_media_id,telegram_media_size,telegram_mime,topic_id,archive_location,archive_path,archived_at)
		VALUES(?,?,?,?,?,?,?,'completed',?,?,?,?,?,?,?,?,?)
		ON CONFLICT(group_id,message_id) DO UPDATE SET group_name=excluded.group_name,file_name=excluded.file_name,file_size=excluded.file_size,
		file_type=excluded.file_type,file_path=excluded.file_path,status='completed',file_hash=excluded.file_hash,
		telegram_media_kind=excluded.telegram_media_kind,telegram_media_id=excluded.telegram_media_id,telegram_media_size=excluded.telegram_media_size,
		telegram_mime=excluded.telegram_mime,topic_id=excluded.topic_id,archive_location=excluded.archive_location,archive_path=excluded.archive_path,
		archived_at=excluded.archived_at,pending_until=NULL`,
		groupID, nullIfEmpty(groupName), m.MessageID, name, f.Size, m.Type, storedPath, sum,
		nullIfEmpty(m.Kind), nullIfEmpty(m.MediaID), telegramSize, nullIfEmpty(m.Mime), topic, archiveLoc, archivePath, archivedAt)
	if err == nil && m.post != nil {
		err = m.post.store(ctx, tx, groupID, m.MessageID)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	kept = true
	return nil
}

func (p *importPost) store(ctx context.Context, tx *sql.Tx, groupID string, messageID int64) error {
	var counted, captionID any
	if p.old {
		counted = time.Now().Unix()
	}
	if p.caption != "" {
		captionID = messageID
	}
	if _, err := tx.ExecContext(ctx, `UPDATE downloads SET posted_at=?,caption=?,caption_id=?,counted_at=COALESCE(counted_at,?),
		media_width=COALESCE(media_width,?),media_height=COALESCE(media_height,?),media_duration_ms=COALESCE(media_duration_ms,?) WHERE group_id=? AND message_id=?`,
		p.date, nullText(p.caption), captionID, counted, nullNum(p.width), nullNum(p.height), nullNum(p.durationMs), groupID, messageID); err != nil {
		return err
	}
	// Old files are no news to the automations; "existing files" of one still
	// takes them.
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_automation_files(automation_id,download_id,trashed)
		SELECT r.id,d.id,0 FROM tgdl_automations r, downloads d WHERE d.group_id=? AND d.message_id=?`, groupID, messageID)
	return err
}

func (a *App) catalogFileExists(stored string) bool {
	rel, ok := catalogRel(stored)
	if !ok {
		return false
	}
	info, err := os.Stat(filepath.Join(a.downloadsDir, filepath.FromSlash(rel)))
	return err == nil && info.Mode().IsRegular()
}

// importPlace copies or moves src under the downloads folder at rel. A
// different file already there keeps its place: the import gets the
// message ID added to its name. src is closed when it was moved. settle ends
// the move: true deletes an original that had to be copied, false puts a moved
// one back.
func importPlace(ctx context.Context, root *os.Root, src *os.File, srcPath, downloadsDir, rel string, messageID int64, move bool) (placed, sum string, settle func(kept bool), err error) {
	settle = func(bool) {}
	if move {
		// Read before it is moved: this takes the time, and may be cancelled.
		if sum, err = fileSHA256(ctx, src); err != nil {
			return "", "", nil, err
		}
	}
	try := func(rel string) (string, error) {
		if move {
			dest := filepath.Join(downloadsDir, filepath.FromSlash(rel))
			if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
				if err := root.MkdirAll(filepath.Dir(filepath.FromSlash(rel)), 0o755); err != nil {
					return "", err
				}
				_ = src.Close()
				if err := os.Rename(srcPath, dest); err == nil {
					settle = func(kept bool) {
						if !kept {
							_ = os.Rename(dest, srcPath)
						}
					}
					return sum, nil
				}
				// Another disk: copy, verify, then remove the original.
				if src, err = os.Open(srcPath); err != nil {
					return "", err
				}
				defer src.Close()
			}
		}
		sum, err := copyVerified(ctx, src, root, rel)
		if err != nil {
			return "", err
		}
		if move {
			settle = func(kept bool) {
				if kept {
					_ = os.Remove(srcPath)
				}
			}
		}
		return sum, nil
	}
	sum, err = try(rel)
	if errors.Is(err, errArchiveDestinationTaken) {
		ext := path.Ext(rel)
		rel = strings.TrimSuffix(rel, ext) + "_" + strconv.FormatInt(messageID, 10) + ext
		sum, err = try(rel)
	}
	if err != nil {
		return "", "", nil, err
	}
	return rel, sum, settle, nil
}
