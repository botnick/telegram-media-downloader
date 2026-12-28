package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Bringing in chats exported by Telegram Desktop, messages and files: a look
// through the export first (what is new, what is here already), then the
// chosen chats. Nothing here talks to Telegram, so chats that are gone from
// it can be read again. What the library already has is never changed.

const (
	exportUploadArea = "export-upload"
	exportBatch      = 500
	exportFiles      = "copy"
	exportFilesMove  = "move"
	exportFilesNone  = "none"
)

type exportChat struct {
	Key         string `json:"key"`     // the chat in the export
	GroupID     string `json:"groupId"` // where it goes
	Name        string `json:"name"`
	Type        string `json:"type"`
	Here        bool   `json:"here"` // among the chats of this server
	Messages    int    `json:"messages"`
	NewMessages int    `json:"newMessages"`
	Files       int    `json:"files"` // that are in the export
	NewFiles    int    `json:"newFiles"`
	NewBytes    int64  `json:"newBytes"`
	Left        int    `json:"left"` // files the export was made without
	First       int    `json:"first,omitempty"`
	Last        int    `json:"last,omitempty"`
	Done        bool   `json:"done,omitempty"`
	Ask         bool   `json:"ask,omitempty"`  // the export does not say which chat it is
	Own         bool   `json:"own,omitempty"`  // so it becomes a chat of its own
	Into        string `json:"into,omitempty"` // or goes to the chat of this name
}

// exportPost is what the scan remembers of a message.
type exportPost struct {
	id, date int
	size     int64 // of its file, 0 without one
}

// exportFound is what the scan knows of a chat besides the numbers shown.
type exportFound struct {
	head  exportHead
	own   string // its number as a chat of its own
	posts []exportPost
	names map[string]bool // who wrote
	group bool            // things happened that happen in groups only
}

type exportJob struct {
	State    string        `json:"state"` // scanning, ready, importing, done, error, cancelled
	Folder   string        `json:"folder,omitempty"`
	Uploaded bool          `json:"uploaded"`
	Error    string        `json:"error,omitempty"`
	Code     string        `json:"code,omitempty"`
	Chats    []*exportChat `json:"chats"`
	Read     int           `json:"read"` // messages looked at so far
	Total    int           `json:"total"`
	Messages int           `json:"messages"` // brought in
	Files    int           `json:"files"`
	Failed   int           `json:"failed"`
	Problems []string      `json:"problems,omitempty"`

	dir   string
	uses  map[string]int // Telegram Desktop writes a file sent twice only once
	found map[string]*exportFound
}

func (j *exportJob) running() bool {
	return j != nil && (j.State == "scanning" || j.State == "importing")
}

type exportState struct {
	mu     sync.Mutex
	job    *exportJob
	cancel context.CancelFunc
	upload string // the folder files are being uploaded to
}

func registerTelegramExportRoutes(mux *http.ServeMux, a *App) {
	admin := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, a.requireAdmin(h)) }
	admin("GET /api/telegram-export", a.handleExportStatus)
	admin("DELETE /api/telegram-export", a.handleExportClear)
	admin("POST /api/telegram-export/scan", a.handleExportScan)
	admin("PUT /api/telegram-export/chat", a.handleExportChat)
	admin("POST /api/telegram-export/import", a.handleExportImport)
	admin("POST /api/telegram-export/cancel", a.handleExportCancel)
	admin("POST /api/telegram-export/uploads", a.handleExportUploads)
	admin("PUT /api/telegram-export/uploads/{id}", a.handleExportUpload)
}

func (a *App) writeExportJob(w http.ResponseWriter, status int) {
	s := &a.exports
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, status, map[string]any{"job": s.job})
}

func (a *App) handleExportStatus(w http.ResponseWriter, _ *http.Request) {
	a.writeExportJob(w, http.StatusOK)
}

func (a *App) handleExportCancel(w http.ResponseWriter, _ *http.Request) {
	s := &a.exports
	s.mu.Lock()
	if s.job.running() && s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	a.writeExportJob(w, http.StatusOK)
}

func (a *App) exportUploadDir() string { return filepath.Join(a.dataDir, exportUploadArea) }

// dropExportUpload deletes uploaded files nobody can use any more.
func (a *App) dropExportUpload() {
	a.exports.mu.Lock()
	a.exports.upload = ""
	a.exports.mu.Unlock()
	if err := os.RemoveAll(a.exportUploadDir()); err != nil {
		a.logf("telegram export: %v", err)
	}
}

// handleExportClear forgets the export; uploaded files that were not brought
// in go with it. A folder of the server is left as it is.
func (a *App) handleExportClear(w http.ResponseWriter, _ *http.Request) {
	s := &a.exports
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.running() {
		writeJSONError(w, http.StatusConflict, "Cancel the running import first")
		return
	}
	s.job, s.cancel, s.upload = nil, nil, ""
	if err := os.RemoveAll(a.exportUploadDir()); err != nil {
		a.logf("telegram export: %v", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": nil})
}

// handleExportUploads makes room for the files of a new export.
func (a *App) handleExportUploads(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Bytes int64 `json:"bytes"`
	}
	if err := decodeBody(w, r, &body); err != nil || body.Bytes < 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid body")
		return
	}
	s := &a.exports
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.running() {
		writeJSONError(w, http.StatusConflict, "An import is already running")
		return
	}
	s.job, s.upload = nil, ""
	if err := os.RemoveAll(a.exportUploadDir()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.checkFree(body.Bytes + restoreSpareBytes); err != nil {
		writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": err.Error(), "code": "no_space"})
		return
	}
	id, err := randomID()
	if err == nil {
		err = os.MkdirAll(filepath.Join(a.exportUploadDir(), id), 0o700)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.upload = id
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

// handleExportUpload stores one file of the export: PUT …?path=photos/a.jpg.
func (a *App) handleExportUpload(w http.ResponseWriter, r *http.Request) {
	id, rel := r.PathValue("id"), filepath.FromSlash(r.URL.Query().Get("path"))
	s := &a.exports
	s.mu.Lock()
	open := id != "" && id == s.upload && s.job == nil
	s.mu.Unlock()
	if !open {
		writeJSONError(w, http.StatusNotFound, "This upload is over. Start again.")
		return
	}
	if rel == "." || !filepath.IsLocal(rel) {
		writeJSONError(w, http.StatusBadRequest, "Invalid path")
		return
	}
	root, err := os.OpenRoot(filepath.Join(a.exportUploadDir(), id))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer root.Close()
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	out, err := root.OpenFile(rel, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	n, err := io.Copy(out, r.Body)
	if err = errors.Join(err, out.Close()); err == nil && r.ContentLength >= 0 && n != r.ContentLength {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		_ = root.Remove(rel)
		writeJSONError(w, http.StatusBadRequest, "Upload failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"size": n})
}

// exportFolder finds the folder of an export from what was typed: the folder,
// or the file that is opened to read it.
func exportFolder(typed string) (string, error) {
	folder := filepath.Clean(strings.TrimSpace(typed))
	if !filepath.IsAbs(folder) {
		return "", exportProblem{"path", "Enter the full path of the folder on the server"}
	}
	if ext := strings.ToLower(filepath.Ext(folder)); (ext == ".json" || ext == ".html") && regularFile(folder) {
		folder = filepath.Dir(folder)
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return "", exportProblem{"no_folder", "Folder not found on the server"}
	}
	for _, name := range []string{"result.json", "messages.html", "export_results.html"} {
		if regularFile(filepath.Join(folder, name)) {
			return folder, nil
		}
	}
	return "", exportProblem{"no_export", "There is no export of Telegram Desktop in this folder"}
}

func writeExportProblem(w http.ResponseWriter, err error) {
	var p exportProblem
	_ = errors.As(err, &p)
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": p.code})
}

func (a *App) handleExportScan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Folder string `json:"folder"`
		Upload string `json:"upload"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid body")
		return
	}
	s := &a.exports
	s.mu.Lock()
	if s.job.running() {
		s.mu.Unlock()
		writeJSONError(w, http.StatusConflict, "An import is already running")
		return
	}
	job := &exportJob{State: "scanning", Chats: []*exportChat{}, uses: map[string]int{}, found: map[string]*exportFound{}}
	var err error
	if body.Upload != "" && body.Upload == s.upload {
		job.Uploaded = true
		job.dir, err = exportFolder(filepath.Join(a.absDataDir(), exportUploadArea, body.Upload))
	} else if body.Upload != "" {
		err = exportProblem{"no_folder", "This upload is over. Start again."}
	} else {
		job.dir, err = exportFolder(body.Folder)
		job.Folder = job.dir
	}
	if err != nil {
		s.mu.Unlock()
		writeExportProblem(w, err)
		return
	}
	s.job = job
	s.mu.Unlock()
	a.startExport(w, r, func(ctx context.Context) error { return a.scanExport(ctx, job) }, "ready")
}

func (a *App) absDataDir() string {
	if abs, err := filepath.Abs(a.dataDir); err == nil {
		return abs
	}
	return a.dataDir
}

// startExport runs work in the background and leaves the job in the state end.
func (a *App) startExport(w http.ResponseWriter, r *http.Request, work func(context.Context) error, end string) {
	s := &a.exports
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	stop := context.AfterFunc(a.ctx, cancel)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	finish := func(err error) {
		stop()
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		if err == nil {
			s.job.State = end
			return
		}
		if errors.Is(err, context.Canceled) {
			s.job.State = "cancelled"
			return
		}
		err = describeExportError(err)
		var p exportProblem
		_ = errors.As(err, &p)
		s.job.State, s.job.Error, s.job.Code = "error", err.Error(), p.code
	}
	if !a.launchMaintenance(func() { finish(work(ctx)) }) {
		finish(errors.New("Server is stopping"))
		writeJSONError(w, http.StatusServiceUnavailable, "Server is stopping")
		return
	}
	a.writeExportJob(w, http.StatusAccepted)
}

func (a *App) exportUpdate(fn func(j *exportJob)) {
	a.exports.mu.Lock()
	defer a.exports.mu.Unlock()
	fn(a.exports.job)
}

// exportSelves are the user IDs of the accounts here.
func (a *App) exportSelves(ctx context.Context) (map[string]bool, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT DISTINCT user_id FROM tgdl_update_state WHERE user_id>0 UNION SELECT DISTINCT self_id FROM tgdl_user_peers WHERE self_id>0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[strconv.FormatInt(id, 10)] = true
	}
	return out, rows.Err()
}

// readExportFolder reads result.json, or the web pages where there is none.
func readExportFolder(ctx context.Context, root *os.Root, chat func(exportHead) (func(*exportMessage) error, error)) error {
	f, err := root.Open("result.json")
	if errors.Is(err, os.ErrNotExist) {
		return readHTMLExport(ctx, root, chat)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return readExport(bufio.NewReaderSize(contextReader{ctx, f}, 1<<20), chat)
}

// exportSize is the size of a file of the export, 0 when it is not there.
func exportSize(root *os.Root, rel string) int64 {
	if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return 0
	}
	info, err := root.Lstat(filepath.FromSlash(rel))
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	return info.Size()
}

// messageIDs reads one column of numbers into a set.
func (a *App) messageIDs(ctx context.Context, query string, args ...any) (map[int]bool, error) {
	rows, err := a.db.Reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (a *App) scanExport(ctx context.Context, job *exportJob) (err error) {
	defer func() {
		if err != nil {
			a.exportUpdate(func(j *exportJob) { j.Chats = []*exportChat{} })
			if job.Uploaded {
				a.dropExportUpload()
			}
		}
	}()
	root, err := os.OpenRoot(job.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	read := 0
	var chats []*exportChat
	err = readExportFolder(ctx, root, func(head exportHead) (func(*exportMessage) error, error) {
		if head.ID <= 0 && head.page == "" {
			return nil, nil
		}
		key := head.key()
		i := slices.IndexFunc(chats, func(c *exportChat) bool { return c.Key == key })
		if i < 0 {
			i = len(chats)
			chats = append(chats, &exportChat{Key: key, GroupID: head.groupID(), Name: head.title(), Type: head.kind(), Ask: head.page != ""})
			own := strconv.FormatInt(exportOwnChat-time.Now().UnixMilli()-int64(i), 10)
			job.found[key] = &exportFound{head: head, own: own, names: map[string]bool{}}
		}
		chat, found := chats[i], job.found[key]
		rows := exportRows{head: head}
		return func(m *exportMessage) error {
			r, file, ok := rows.row(m)
			if read++; read%200 == 0 {
				a.exportUpdate(func(j *exportJob) { j.Read = read })
			}
			if !ok {
				return ctx.Err()
			}
			size := exportSize(root, file.rel)
			if size > 0 {
				job.uses[file.rel]++
				chat.Files++
			} else if file.kind != "" {
				chat.Left++
			}
			found.posts = append(found.posts, exportPost{r.messageID, r.date, size})
			if m.Type == "message" && len(found.names) < 4 {
				found.names[m.From] = true
			}
			found.group = found.group || m.ID < 0 || r.topicID != 0 || m.Action == "invite_members" || m.Action == "create_group" || m.Action == "remove_members"
			chat.Messages++
			if chat.First == 0 || r.date < chat.First {
				chat.First = r.date
			}
			chat.Last = max(chat.Last, r.date)
			return ctx.Err()
		}, nil
	})
	if err != nil {
		return err
	}
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	groups := configuredGroups(cfg)
	if err := a.aimExport(ctx, job, chats, groups); err != nil {
		return err
	}
	for _, chat := range chats {
		if name := toString(groups[chat.GroupID]["name"]); name != "" && !chat.Ask {
			chat.Name = name
		}
		if err := a.countExport(ctx, chat, job.found[chat.Key].posts, groups); err != nil {
			return err
		}
	}
	a.exportUpdate(func(j *exportJob) { j.Read, j.Chats = read, chats })
	return nil
}

// countExport says how much of the chat is new where it goes.
func (a *App) countExport(ctx context.Context, chat *exportChat, posts []exportPost, groups map[string]map[string]any) error {
	messages, err := a.messageIDs(ctx, `SELECT message_id FROM tgdl_chat_messages WHERE group_id=?`, chat.GroupID)
	if err != nil {
		return err
	}
	files, err := a.messageIDs(ctx, `SELECT message_id FROM downloads WHERE group_id=? AND status='completed' AND (archive_location IS NOT NULL OR COALESCE(file_path,'')<>'')`, chat.GroupID)
	if err != nil {
		return err
	}
	chat.Here, chat.NewMessages, chat.NewFiles, chat.NewBytes = groups[chat.GroupID] != nil, 0, 0, 0
	for _, p := range posts {
		if !messages[p.id] {
			chat.NewMessages++
		}
		if p.size > 0 && !files[p.id] {
			chat.NewFiles++
			chat.NewBytes += p.size
		}
	}
	return nil
}

// kind guesses what a chat is that the export does not say it of.
func (f *exportFound) kind() string {
	switch title := f.head.title(); {
	case f.head.Type != "":
		return f.head.kind()
	case f.group || len(f.names) > 2:
		return "group"
	case len(f.names) == 1 && f.names[title]:
		return "channel"
	}
	return "user"
}

// aimExport finds the chats that an export made of web pages is from: those
// with the same messages at the same time, else the only one of that name. One
// of result.json says its chat, but people and small groups number messages
// for each account, so the export of another account is not that chat.
func (a *App) aimExport(ctx context.Context, job *exportJob, chats []*exportChat, groups map[string]map[string]any) error {
	taken, named := map[string]bool{}, map[string]int{}
	for _, c := range chats {
		named[c.Name]++
	}
	for _, c := range chats {
		found := job.found[c.Key]
		if !c.Ask && !found.head.channel() {
			_, other, err := a.compareExport(ctx, c.GroupID, found.posts)
			if err != nil {
				return err
			}
			c.Ask = other > 0
		}
		if !c.Ask {
			taken[c.GroupID] = true
			continue
		}
		best, most, sameName := "", 0, []string{}
		for id, g := range groups {
			same, other, err := a.compareExport(ctx, id, found.posts)
			if err != nil {
				return err
			}
			if taken[id] || other > 0 {
				continue
			}
			if same > most {
				best, most = id, same
			}
			if kind := toString(g["type"]); strings.TrimSpace(toString(g["name"])) == c.Name && (kind == "" || found.head.Type == "" || kind == found.kind()) {
				sameName = append(sameName, id)
			}
		}
		if best == "" && found.head.page != "" && len(sameName) == 1 && named[c.Name] == 1 {
			best = sameName[0]
		}
		c.GroupID, c.Type, c.Own = best, found.kind(), best == ""
		if c.Own {
			c.GroupID = found.own
		} else {
			c.Into = firstNonEmpty(toString(groups[best]["name"]), best)
			c.Type = firstNonEmpty(toString(groups[best]["type"]), c.Type)
		}
		taken[c.GroupID] = true
	}
	return nil
}

// compareExport looks up some of the messages in a chat here: how many are
// the same, and how many are others with the same number.
func (a *App) compareExport(ctx context.Context, groupID string, posts []exportPost) (same, other int, err error) {
	picked := map[int]int{}
	for i, p := range posts {
		if p.id < exportOldID && (i >= len(posts)-60 || i%(len(posts)/60+1) == 0) {
			picked[p.id] = p.date
		}
	}
	ids := make([]int, 0, len(picked))
	for id := range picked {
		ids = append(ids, id)
	}
	list, _ := json.Marshal(ids)
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id,date FROM tgdl_chat_messages WHERE group_id=?1 AND service IS NULL AND message_id IN (SELECT value FROM json_each(?2))
		UNION ALL SELECT message_id,posted_at FROM downloads WHERE group_id=?1 AND posted_at>0 AND message_id IN (SELECT value FROM json_each(?2))`, groupID, string(list))
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, date int
		if err := rows.Scan(&id, &date); err != nil {
			return 0, 0, err
		}
		// Older exports do not say their time zone: whole quarters of an hour
		// apart is the same time.
		if d := date - picked[id]; d%900 == 0 && d >= -26*3600 && d <= 26*3600 {
			same++
		} else {
			other++
		}
	}
	return same, other, rows.Err()
}

// handleExportChat says which chat one of the export is: {key, groupId, name,
// type}, without groupId a chat of its own.
func (a *App) handleExportChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key     string `json:"key"`
		GroupID string `json:"groupId"`
		Name    string `json:"name"`
		Type    string `json:"type"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid body")
		return
	}
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	groups := configuredGroups(cfg)
	s := &a.exports
	s.mu.Lock()
	job := s.job
	var chat *exportChat
	taken := false
	if job != nil && !job.running() {
		for _, c := range job.Chats {
			if c.Key == body.Key && c.Ask && !c.Done {
				chat = c
			} else if c.GroupID == body.GroupID {
				taken = true
			}
		}
	}
	s.mu.Unlock()
	if chat == nil {
		writeJSONError(w, http.StatusConflict, "This chat cannot be changed now")
		return
	}
	found := job.found[body.Key]
	next := *chat
	if next.GroupID, next.Own = body.GroupID, body.GroupID == ""; next.Own {
		next.GroupID, next.Type, next.Into = found.own, found.kind(), ""
	} else {
		if id, err := strconv.ParseInt(body.GroupID, 10, 64); err != nil || id == 0 || strconv.FormatInt(id, 10) != body.GroupID {
			writeJSONError(w, http.StatusBadRequest, "Invalid groupId")
			return
		}
		if taken {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "Another chat of this export goes there already", "code": "taken"})
			return
		}
		_, other, err := a.compareExport(r.Context(), body.GroupID, found.posts)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if other > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "That chat has other messages with the same numbers", "code": "other_chat"})
			return
		}
		next.Type = firstNonEmpty(toString(groups[body.GroupID]["type"]), body.Type, found.kind())
		next.Into = firstNonEmpty(toString(groups[body.GroupID]["name"]), strings.TrimSpace(body.Name), next.Name)
	}
	if err := a.countExport(r.Context(), &next, found.posts, groups); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	if s.job == job && !job.running() && !chat.Done {
		*chat = next
	}
	s.mu.Unlock()
	a.writeExportJob(w, http.StatusOK)
}

// sameDisk tries whether a file can be moved from one folder to the other.
func sameDisk(from, to string) bool {
	f, err := os.CreateTemp(from, ".tgdl-part-")
	if err != nil {
		return false
	}
	_ = f.Close()
	there := filepath.Join(to, filepath.Base(f.Name()))
	if err := os.Rename(f.Name(), there); err != nil {
		_ = os.Remove(f.Name())
		return false
	}
	_ = os.Remove(there)
	return true
}

func (a *App) handleExportImport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Chats []string `json:"chats"`
		Files string   `json:"files"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid body")
		return
	}
	if body.Files != exportFiles && body.Files != exportFilesMove && body.Files != exportFilesNone {
		writeJSONError(w, http.StatusBadRequest, "files must be copy, move or none")
		return
	}
	s := &a.exports
	s.mu.Lock()
	job := s.job
	if job == nil || job.running() || len(job.Chats) == 0 {
		s.mu.Unlock()
		writeJSONError(w, http.StatusConflict, "Look through an export first")
		return
	}
	chosen, total := map[string]bool{}, 0
	var bytes int64
	for _, c := range job.Chats {
		if slices.Contains(body.Chats, c.Key) {
			chosen[c.Key] = true
			total += c.Messages
			bytes += c.NewBytes
		}
	}
	if len(chosen) == 0 {
		s.mu.Unlock()
		writeJSONError(w, http.StatusBadRequest, "Choose at least one chat")
		return
	}
	if body.Files == exportFiles && !job.Uploaded || body.Files != exportFilesNone && !sameDisk(job.dir, a.downloadsDir) {
		if free, err := diskFreeBytes(a.downloadsDir); err == nil && free < uint64(bytes)+restoreSpareBytes {
			s.mu.Unlock()
			writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": fmt.Sprintf("not enough free disk space: %s needed, %s free", formatBytes(bytes), formatBytes(int64(free))), "code": "no_space"})
			return
		}
	}
	job.State, job.Error, job.Code = "importing", "", ""
	job.Read, job.Total, job.Messages, job.Files, job.Failed, job.Problems = 0, total, 0, 0, 0, nil
	mode := body.Files
	if job.Uploaded && mode == exportFiles {
		mode = exportFilesMove // the upload is ours, and goes afterwards
	}
	s.mu.Unlock()
	a.startExport(w, r, func(ctx context.Context) error { return a.importExport(ctx, job, chosen, mode) }, "done")
}

// ensureExportChat puts the chat among those of this server, not monitored,
// with its messages open to read.
func (a *App) ensureExportChat(ctx context.Context, head exportHead) (string, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return "", err
	}
	id := head.groupID()
	group := configuredGroups(cfg)[id]
	if group != nil && group["archiveMessages"] == true {
		return firstNonEmpty(toString(group["name"]), head.title()), nil
	}
	if group == nil {
		filters, _ := newChatDefaults(cfg)
		group = map[string]any{"id": id, "name": head.title(), "type": head.kind(), "enabled": false, "filters": filters}
		groups, _ := cfg["groups"].([]any)
		cfg["groups"] = append(groups, group)
	}
	group["archiveMessages"] = true
	if err := a.config.Save(ctx, cfg); err != nil {
		return "", err
	}
	if a.hub != nil {
		a.hub.Broadcast(ws.Event{Type: "config_updated"})
	}
	return firstNonEmpty(toString(group["name"]), head.title()), nil
}

func (a *App) importExport(ctx context.Context, job *exportJob, chosen map[string]bool, mode string) error {
	selves, err := a.exportSelves(ctx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.downloadsDir, 0o755); err != nil {
		return err
	}
	source, err := os.OpenRoot(job.dir)
	if err != nil {
		return err
	}
	defer source.Close()
	downloads, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		return err
	}
	defer downloads.Close()
	unseen, _, err := a.unseenCountsByGroup(ctx)
	if err != nil {
		return err
	}
	batch := exportWriter{app: a, job: job, mode: mode, source: source, downloads: downloads, uses: maps.Clone(job.uses)}
	var last, lastKey string
	failed := 0 // before this chat
	finished := func() error {
		if last == "" {
			return nil
		}
		if err := batch.flush(ctx); err != nil {
			return err
		}
		// Old messages are no news. A chat that had some keeps its number.
		if unseen[last] == nil {
			if err := a.markSeen(ctx, last, "all", unseenCursor{}); err != nil {
				return err
			}
		}
		i := slices.IndexFunc(job.Chats, func(c *exportChat) bool { return c.Key == lastKey })
		next := *job.Chats[i]
		if next.Done, next.Here = job.Failed == failed, true; !next.Done {
			// What failed can be tried again.
			cfg, err := a.config.Load(ctx)
			if err != nil {
				return err
			}
			if err := a.countExport(ctx, &next, job.found[lastKey].posts, configuredGroups(cfg)); err != nil {
				return err
			}
		}
		a.exportUpdate(func(j *exportJob) { *j.Chats[i] = next })
		last = ""
		return nil
	}
	err = readExportFolder(ctx, source, func(head exportHead) (func(*exportMessage) error, error) {
		if err := finished(); err != nil {
			return nil, err
		}
		key := head.key()
		if head.ID <= 0 && head.page == "" || !chosen[key] {
			return nil, nil
		}
		i := slices.IndexFunc(job.Chats, func(c *exportChat) bool { return c.Key == key })
		if i < 0 {
			return nil, errors.New("the export changed since it was looked through")
		}
		if job.Chats[i].Ask {
			head.Name = firstNonEmpty(job.Chats[i].Into, job.Chats[i].Name)
			head.aim(job.Chats[i].GroupID, job.Chats[i].Type)
		}
		id := head.groupID()
		name, err := a.ensureExportChat(ctx, head)
		if err != nil {
			return nil, err
		}
		last, lastKey, batch.groupID, batch.name, failed = id, key, id, name, job.Failed
		self := map[string]bool{strconv.FormatInt(head.self, 10): head.self > 0}
		for one := range selves {
			self[one] = true
		}
		rows := exportRows{head: head, self: self}
		if head.page != "" {
			if rows.names, err = a.exportNames(ctx, head, job.found[key]); err != nil {
				return nil, err
			}
		}
		return func(m *exportMessage) error {
			if r, file, ok := rows.row(m); ok {
				batch.rows = append(batch.rows, r)
				batch.files = append(batch.files, file)
			}
			if len(batch.rows) < exportBatch {
				return nil
			}
			return batch.flush(ctx)
		}, nil
	})
	if err == nil {
		err = finished()
	}
	if err != nil && last != "" && unseen[last] == nil {
		// Half a chat is no news either, and next time it is not known any more.
		if err := a.markSeen(context.WithoutCancel(ctx), last, "all", unseenCursor{}); err != nil {
			a.logf("telegram export: %v", err)
		}
	}
	a.broadcastStatsUpdate(context.WithoutCancel(ctx))
	a.notifyUnseen()
	if err == nil && job.Uploaded && !slices.ContainsFunc(job.Chats, func(c *exportChat) bool { return !c.Done && c.NewMessages+c.NewFiles > 0 }) {
		source.Close() // Windows deletes no folder that is open
		a.dropExportUpload()
	}
	return err
}

// exportNames says whose the names in an export without IDs are: what the
// chat's messages here say, and in a chat of two whoever is not the other.
func (a *App) exportNames(ctx context.Context, head exportHead, found *exportFound) (map[string]string, error) {
	out := map[string]string{}
	if head.selfName != "" {
		out[head.selfName] = "self"
	}
	if head.kind() == "user" || head.kind() == "bot" {
		title := found.head.title()
		if head.ID > 0 {
			out[title] = strconv.FormatInt(head.ID, 10)
		}
		if len(found.names) == 2 && found.names[title] {
			for name := range found.names {
				if name != title {
					out[name] = "self"
				}
			}
		}
	}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT sender_name,MIN(sender_id) FROM tgdl_chat_messages WHERE group_id=? AND sender_name<>'' AND sender_id<>'' GROUP BY sender_name HAVING MIN(sender_id)=MAX(sender_id)`, head.groupID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

// exportWriter stores messages in batches, then the files that came with them.
type exportWriter struct {
	app               *App
	job               *exportJob
	mode              string
	source, downloads *os.Root
	groupID, name     string
	uses              map[string]int // messages that still need the file
	rows              []archivedMessage
	files             []exportFile
}

func (x *exportWriter) flush(ctx context.Context) error {
	a := x.app
	if len(x.rows) == 0 {
		return nil
	}
	if err := a.mediaWritable(ctx); err != nil {
		return err
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now, added := time.Now().UnixMilli(), 0
	for _, r := range x.rows {
		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_chat_messages(group_id,message_id,channel_id,date,edit_date,sender_id,sender_name,post_author,text,entities,reply_to,topic_id,forward,service,media_kind,media_name,archived_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.groupID, r.messageID, r.channelID, r.date, nullNum(r.editDate), nullText(r.senderID), nullText(r.senderName), nullText(r.postAuthor), r.text, nullText(r.entities),
			nullNum(r.replyTo), nullNum(r.topicID), nullText(r.forward), nullText(r.service), nullText(r.mediaKind), nullText(r.mediaName), now)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		added += int(n)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.exportUpdate(func(j *exportJob) { j.Messages += added })
	for i, file := range x.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if size := exportSize(x.source, file.rel); size > 0 && x.mode != exportFilesNone {
			err = x.place(ctx, x.rows[i], file, size)
		} else {
			err = errImportSkip
		}
		a.exportUpdate(func(j *exportJob) {
			j.Read++
			switch {
			case err == nil:
				j.Files++
			case !errors.Is(err, errImportSkip) && ctx.Err() == nil:
				j.Failed++
				if len(j.Problems) < 20 {
					j.Problems = append(j.Problems, file.rel+": "+err.Error())
				}
			}
		})
	}
	x.rows, x.files = x.rows[:0], x.files[:0]
	return ctx.Err()
}

func (x *exportWriter) place(ctx context.Context, r archivedMessage, file exportFile, size int64) error {
	mode := x.mode
	if x.uses[file.rel]--; mode == exportFilesMove && x.uses[file.rel] > 0 {
		mode = exportFiles
	}
	post := &importPost{date: r.date, caption: r.text, width: file.width, height: file.height, durationMs: file.durationMs, old: r.messageID >= exportOldID}
	return x.app.importOne(ctx, x.downloads, mode, x.job.dir, "", "", "", x.groupID, x.name,
		importFile{Rel: file.rel, Name: file.name, Size: size},
		importMedia{MessageID: int64(r.messageID), Type: file.kind, Mime: file.mime, Size: size, TopicID: r.topicID, post: post})
}
