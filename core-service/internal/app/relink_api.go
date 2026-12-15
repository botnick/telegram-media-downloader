package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Relink (#144): catalog entries without their Telegram message. A reindex
// gives a file whose name has no message number a negative placeholder id,
// so the viewer cannot open its message and a backfill does not recognise
// it. Relink reads the chat's history (nothing is downloaded), matches those
// entries to their messages with the import matcher (#129), lets a person
// review the unsure ones, and then only rewrites catalog fields: the file,
// its path, history and archive location stay as they are. The same scan
// fills in Telegram media details missing on entries that do have their
// message, which lets backfills recognise them.

const relinkListLimit = 1000

// relinkHistoryForTest replaces the Telegram history read in tests.
var relinkHistoryForTest func(groupID string) ([]importMedia, error)

type relinkChat struct {
	GroupID         string `json:"groupId"`
	Name            string `json:"name"`
	Unlinked        int    `json:"unlinked"`
	State           string `json:"state"` // waiting, scanning, done, error
	Error           string `json:"error,omitempty"`
	MessagesScanned int    `json:"messagesScanned"`
	MediaFound      int    `json:"mediaFound"`
}

type relinkEntry struct {
	DownloadID int64             `json:"downloadId"`
	GroupID    string            `json:"groupId"`
	GroupName  string            `json:"groupName"`
	Name       string            `json:"name"`
	Size       int64             `json:"size"`
	Path       string            `json:"path"`
	Status     string            `json:"status"` // matched, review, duplicate, not_found, unscanned, linked
	Method     string            `json:"method,omitempty"`
	Message    *importMediaView  `json:"message,omitempty"`
	Candidates []importMediaView `json:"candidates,omitempty"`
}

// relinkFill is an entry that has its message but lacks the media details.
type relinkFill struct {
	downloadID int64
	media      importMedia
}

type relinkJob struct {
	ID         string       `json:"id"`
	GroupID    string       `json:"groupId,omitempty"` // empty: every chat with unlinked entries
	State      string       `json:"state"`             // scanning, ready, applying, done, error, cancelled
	Error      string       `json:"error,omitempty"`
	StartedAt  int64        `json:"startedAt"`
	FinishedAt int64        `json:"finishedAt,omitempty"`
	Chats      []relinkChat `json:"chats"`
	Fillable   int          `json:"fillable"`
	Applied    struct {
		Total   int      `json:"total"`
		Done    int      `json:"done"`
		Skipped int      `json:"skipped"`
		Failed  int      `json:"failed"`
		Filled  int      `json:"filled"`
		Errors  []string `json:"errors,omitempty"`
	} `json:"applied"`

	entries []relinkEntry
	media   map[string]map[int64]importMedia // group → message → media, for entries only
	fills   []relinkFill
}

type relinkState struct {
	mu        sync.Mutex
	job       *relinkJob
	cancel    context.CancelFunc
	broadcast time.Time
}

func registerRelinkRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/maintenance/relink", admin(a.handleRelinkStatus))
	mux.Handle("POST /api/maintenance/relink/scan", admin(a.handleRelinkScan))
	mux.Handle("POST /api/maintenance/relink/apply", admin(a.handleRelinkApply))
	mux.Handle("POST /api/maintenance/relink/cancel", admin(a.handleRelinkCancel))
	mux.Handle("DELETE /api/maintenance/relink", admin(a.handleRelinkClear))
}

func (j *relinkJob) running() bool {
	return j != nil && (j.State == "scanning" || j.State == "applying")
}

func (j *relinkJob) counts() map[string]int {
	out := map[string]int{"matched": 0, "review": 0, "duplicate": 0, "not_found": 0, "unscanned": 0, "linked": 0}
	for _, e := range j.entries {
		out[e.Status]++
	}
	return out
}

// snapshot copies the public fields; the caller holds the lock.
func (j *relinkJob) snapshot() map[string]any {
	if j == nil {
		return map[string]any{"job": nil}
	}
	c := *j
	c.Chats = append([]relinkChat(nil), j.Chats...)
	c.Applied.Errors = append([]string(nil), j.Applied.Errors...)
	return map[string]any{"job": c, "counts": j.counts()}
}

// list returns the entries for the review screen, the ones needing a
// decision first.
func (j *relinkJob) list() []relinkEntry {
	rank := map[string]int{"review": 0, "matched": 1, "duplicate": 2, "not_found": 3, "unscanned": 4, "linked": 5}
	out := append([]relinkEntry(nil), j.entries...)
	sort.SliceStable(out, func(x, y int) bool { return rank[out[x].Status] < rank[out[y].Status] })
	return out[:min(len(out), relinkListLimit)]
}

func (a *App) relinkUpdate(fn func(j *relinkJob), force bool) {
	s := &a.relink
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
	a.hub.Broadcast(ws.Event{Type: "relink_progress", Flat: true, Payload: payload})
}

// unlinkedWhere selects catalog entries without a real message id. Stories
// are keyed by story id and have no message to link.
const unlinkedWhere = `message_id <= 0 AND COALESCE(file_type,'') <> 'stories'`

func (a *App) handleRelinkStatus(w http.ResponseWriter, r *http.Request) {
	var unlinked int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM downloads WHERE `+unlinkedWhere).Scan(&unlinked); err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	s := &a.relink
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.job.snapshot()
	out["unlinked"] = unlinked
	if s.job != nil && !s.job.running() {
		out["entries"] = s.job.list()
	}
	writeJSON(w, 200, out)
}

func (a *App) handleRelinkScan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GroupID string `json:"groupId"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	body.GroupID = strings.TrimSpace(body.GroupID)
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	groups := configuredGroups(cfg)
	var chats []relinkChat
	if body.GroupID != "" {
		c := relinkChat{GroupID: body.GroupID, State: "waiting", Name: toString(groups[body.GroupID]["name"])}
		if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(MAX(group_name),'') FROM downloads WHERE group_id=? AND `+unlinkedWhere, body.GroupID).Scan(&c.Unlinked, &c.Name); err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		if name := toString(groups[body.GroupID]["name"]); name != "" {
			c.Name = name
		}
		chats = append(chats, c)
	} else {
		rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT group_id, COALESCE(MAX(group_name),''), COUNT(*) FROM downloads WHERE `+unlinkedWhere+` GROUP BY group_id ORDER BY COUNT(*) DESC`)
		if err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		for rows.Next() {
			c := relinkChat{State: "waiting"}
			if err := rows.Scan(&c.GroupID, &c.Name, &c.Unlinked); err != nil {
				rows.Close()
				writeJSONError(w, 500, err.Error())
				return
			}
			if name := toString(groups[c.GroupID]["name"]); name != "" {
				c.Name = name
			}
			chats = append(chats, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		if len(chats) == 0 {
			writeJSONError(w, 400, "Every file in the library is already linked to its message")
			return
		}
	}
	accounts := map[string]string{}
	for _, c := range chats {
		accounts[c.GroupID] = toString(groups[c.GroupID]["monitorAccount"])
	}
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	j := &relinkJob{ID: fmt.Sprintf("%x", buf), GroupID: body.GroupID, State: "scanning", StartedAt: time.Now().UnixMilli(), Chats: chats}
	s := &a.relink
	s.mu.Lock()
	if s.job.running() {
		s.mu.Unlock()
		writeJSONError(w, 409, "A relink is already running")
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	s.job, s.cancel = j, cancel
	out := j.snapshot()
	s.mu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		a.runRelinkScan(ctx, accounts)
	}) {
		cancel()
		a.relinkFail(errors.New("Server is stopping"))
		writeJSONError(w, 503, "Server is stopping")
		return
	}
	writeJSON(w, 202, out)
}

func (a *App) relinkFail(err error) {
	a.relinkUpdate(func(j *relinkJob) {
		j.FinishedAt = time.Now().UnixMilli()
		if errors.Is(err, context.Canceled) {
			j.State, j.Error = "cancelled", ""
			return
		}
		j.State, j.Error = "error", err.Error()
	}, true)
}

type relinkRow struct {
	id         int64
	name, path string
	size       int64
}

func (a *App) runRelinkScan(ctx context.Context, accounts map[string]string) {
	a.relink.mu.Lock()
	chats := append([]relinkChat(nil), a.relink.job.Chats...)
	a.relink.mu.Unlock()
	for ci, chat := range chats {
		if ctx.Err() != nil {
			a.relinkFail(ctx.Err())
			return
		}
		setChat := func(fn func(c *relinkChat), force bool) {
			a.relinkUpdate(func(j *relinkJob) { fn(&j.Chats[ci]) }, force)
		}
		setChat(func(c *relinkChat) { c.State = "scanning" }, true)
		entries, media, fills, err := a.relinkChat(ctx, chat, accounts[chat.GroupID], func(scanned, found int) {
			setChat(func(c *relinkChat) { c.MessagesScanned, c.MediaFound = scanned, found }, false)
		})
		if err != nil && errors.Is(err, context.Canceled) {
			a.relinkFail(err)
			return
		}
		a.relinkUpdate(func(j *relinkJob) {
			c := &j.Chats[ci]
			c.State = "done"
			if err != nil {
				c.State, c.Error = "error", err.Error()
			}
			j.entries = append(j.entries, entries...)
			if media != nil {
				if j.media == nil {
					j.media = map[string]map[int64]importMedia{}
				}
				j.media[chat.GroupID] = media
			}
			j.fills = append(j.fills, fills...)
			j.Fillable = len(j.fills)
		}, true)
	}
	a.relinkUpdate(func(j *relinkJob) { j.State, j.FinishedAt = "ready", time.Now().UnixMilli() }, true)
}

// relinkChat scans one chat. On a history error it still returns the
// chat's entries, marked unscanned, so the report lists them.
func (a *App) relinkChat(ctx context.Context, chat relinkChat, accountID string, progress func(scanned, found int)) ([]relinkEntry, map[int64]importMedia, []relinkFill, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id, COALESCE(file_name,''), COALESCE(file_path,''), COALESCE(file_size,0) FROM downloads WHERE group_id=? AND `+unlinkedWhere+` ORDER BY id`, chat.GroupID)
	if err != nil {
		return nil, nil, nil, err
	}
	var unlinked []relinkRow
	for rows.Next() {
		var r relinkRow
		if err := rows.Scan(&r.id, &r.name, &r.path, &r.size); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		unlinked = append(unlinked, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	entry := func(r relinkRow, status string) relinkEntry {
		return relinkEntry{DownloadID: r.id, GroupID: chat.GroupID, GroupName: chat.Name, Name: r.name, Size: r.size, Path: r.path, Status: status}
	}
	if strings.HasPrefix(chat.GroupID, "unknown:") {
		out := make([]relinkEntry, 0, len(unlinked))
		for _, r := range unlinked {
			out = append(out, entry(r, "unscanned"))
		}
		return out, nil, nil, errors.New("The chat this folder belongs to is unknown; resolve it in Recovery first")
	}
	var history []importMedia
	if relinkHistoryForTest != nil {
		history, err = relinkHistoryForTest(chat.GroupID)
	} else {
		history, _, err = a.importHistory(ctx, accountID, chat.GroupID, progress)
	}
	if err != nil {
		out := make([]relinkEntry, 0, len(unlinked))
		for _, r := range unlinked {
			out = append(out, entry(r, "unscanned"))
		}
		return out, nil, nil, err
	}
	// Messages that already have their own entry.
	type linked struct {
		id, size  int64
		messageID int64
		hasMedia  bool
	}
	var owned []linked
	rows, err = a.db.Reader.QueryContext(ctx, `SELECT id, message_id, COALESCE(file_size,0), telegram_media_id IS NOT NULL AND telegram_media_id <> '' FROM downloads WHERE group_id=? AND message_id > 0 AND COALESCE(file_type,'') <> 'stories'`, chat.GroupID)
	if err != nil {
		return nil, nil, nil, err
	}
	ownedIDs := map[int64]bool{}
	for rows.Next() {
		var l linked
		if err := rows.Scan(&l.id, &l.messageID, &l.size, &l.hasMedia); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		owned = append(owned, l)
		ownedIDs[l.messageID] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	byID := make(map[int64]importMedia, len(history))
	for i := range history {
		history[i].Owned = ownedIDs[history[i].MessageID]
		byID[history[i].MessageID] = history[i]
	}
	var fills []relinkFill
	for _, l := range owned {
		m, ok := byID[l.messageID]
		if !l.hasMedia && ok && m.MediaID != "" && (l.size <= 0 || m.Size <= 0 || l.size == m.Size) {
			fills = append(fills, relinkFill{downloadID: l.id, media: m})
		}
	}
	files := make([]importFile, len(unlinked))
	for i, r := range unlinked {
		files[i] = importFile{Rel: r.path, Name: r.name, Size: r.size}
	}
	result := matchImport(files, history)
	used := map[int64]importMedia{}
	view := func(id int64) importMediaView {
		m := byID[id]
		used[id] = m
		return importMediaView{m.MessageID, m.Date, m.Name, m.Type, m.Size}
	}
	out := make([]relinkEntry, 0, len(unlinked))
	for _, p := range result.Matched {
		e := entry(unlinked[p.File], "matched")
		e.Method = p.Method
		v := view(p.MessageID)
		e.Message = &v
		out = append(out, e)
	}
	for _, rv := range result.Review {
		e := entry(unlinked[rv.File], "review")
		e.Method = rv.Method
		for _, id := range rv.Candidates {
			e.Candidates = append(e.Candidates, view(id))
		}
		out = append(out, e)
	}
	for _, fi := range result.Already {
		out = append(out, entry(unlinked[fi], "duplicate"))
	}
	for _, fi := range result.Unmatched {
		out = append(out, entry(unlinked[fi], "not_found"))
	}
	return out, used, fills, nil
}

type relinkPick struct {
	DownloadID int64 `json:"downloadId"`
	MessageID  int64 `json:"messageId"`
}

type relinkPair struct {
	entry relinkEntry
	media importMedia
}

func (a *App) handleRelinkApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Matched bool         `json:"matched"` // link every confident match
		Skip    []int64      `json:"skip"`    // confident matches to leave out
		Picks   []relinkPick `json:"picks"`   // reviewed entries and the message chosen for each
		Fill    bool         `json:"fill"`    // fill in missing media details
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeJSONError(w, 400, "Invalid body")
		return
	}
	s := &a.relink
	s.mu.Lock()
	j := s.job
	switch {
	case j == nil || (j.State != "ready" && j.State != "done"):
		s.mu.Unlock()
		writeJSONError(w, 409, "Scan first")
		return
	}
	skip := map[int64]bool{}
	for _, id := range body.Skip {
		skip[id] = true
	}
	byDownload := map[int64]relinkEntry{}
	for _, e := range j.entries {
		byDownload[e.DownloadID] = e
	}
	var pairs []relinkPair
	used := map[string]bool{}
	key := func(group string, id int64) string { return group + "/" + strconv.FormatInt(id, 10) }
	if body.Matched {
		for _, e := range j.entries {
			if e.Status == "matched" && !skip[e.DownloadID] {
				pairs = append(pairs, relinkPair{e, j.media[e.GroupID][e.Message.MessageID]})
				used[key(e.GroupID, e.Message.MessageID)] = true
			}
		}
	}
	for _, pick := range body.Picks {
		e, ok := byDownload[pick.DownloadID]
		valid := false
		if ok && e.Status == "review" {
			for _, c := range e.Candidates {
				valid = valid || c.MessageID == pick.MessageID
			}
		}
		if !valid {
			s.mu.Unlock()
			writeJSONError(w, 400, fmt.Sprintf("A reviewed choice does not belong to this scan: %d", pick.DownloadID))
			return
		}
		if used[key(e.GroupID, pick.MessageID)] {
			s.mu.Unlock()
			writeJSONError(w, 400, fmt.Sprintf("Message %d was chosen for two files", pick.MessageID))
			return
		}
		used[key(e.GroupID, pick.MessageID)] = true
		e.Method = "reviewed"
		pairs = append(pairs, relinkPair{e, j.media[e.GroupID][pick.MessageID]})
	}
	var fills []relinkFill
	if body.Fill {
		fills = j.fills
	}
	if len(pairs) == 0 && len(fills) == 0 {
		s.mu.Unlock()
		writeJSONError(w, 400, "Nothing selected")
		return
	}
	j.State, j.FinishedAt, j.Error = "applying", 0, ""
	j.Applied.Total, j.Applied.Done, j.Applied.Skipped, j.Applied.Failed, j.Applied.Filled, j.Applied.Errors = len(pairs), 0, 0, 0, 0, nil
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	s.cancel = cancel
	out := j.snapshot()
	s.mu.Unlock()
	if !a.launchMaintenance(func() {
		defer cancel()
		a.runRelinkApply(ctx, pairs, fills)
	}) {
		cancel()
		a.relinkFail(errors.New("Server is stopping"))
		writeJSONError(w, 503, "Server is stopping")
		return
	}
	writeJSON(w, 202, out)
}

var errRelinkTaken = errors.New("the message already has its own entry")

// relinkOne gives a catalog entry its real message. Only catalog fields
// change; the guard on message_id keeps an entry linked meanwhile as is.
func (a *App) relinkOne(ctx context.Context, p relinkPair) error {
	m := p.media
	if m.MessageID <= 0 {
		return errors.New("message not found in the scan")
	}
	var topic any
	if m.TopicID > 0 {
		topic = m.TopicID
	}
	res, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET message_id=?, telegram_media_kind=?, telegram_media_id=?, telegram_media_size=?,
		telegram_mime=COALESCE(?, telegram_mime), topic_id=COALESCE(?, topic_id)
		WHERE id=? AND group_id=? AND message_id <= 0
		AND NOT EXISTS(SELECT 1 FROM downloads o WHERE o.group_id=? AND o.message_id=?)`,
		m.MessageID, nullIfEmpty(m.Kind), nullIfEmpty(m.MediaID), m.Size, nullIfEmpty(m.Mime), topic,
		p.entry.DownloadID, p.entry.GroupID, p.entry.GroupID, m.MessageID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return errRelinkTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errRelinkTaken
	}
	return nil
}

func (a *App) runRelinkApply(ctx context.Context, pairs []relinkPair, fills []relinkFill) {
	linked := map[int64]int64{}
	for _, p := range pairs {
		if ctx.Err() != nil {
			a.relinkFail(ctx.Err())
			return
		}
		err := a.relinkOne(ctx, p)
		if err == nil {
			linked[p.entry.DownloadID] = p.media.MessageID
		}
		a.relinkUpdate(func(j *relinkJob) {
			switch {
			case err == nil:
				j.Applied.Done++
			case errors.Is(err, errRelinkTaken):
				j.Applied.Skipped++
			default:
				j.Applied.Failed++
				if len(j.Applied.Errors) < 20 {
					j.Applied.Errors = append(j.Applied.Errors, p.entry.Name+": "+err.Error())
				}
			}
		}, false)
	}
	filled := 0
	for _, f := range fills {
		if ctx.Err() != nil {
			a.relinkFail(ctx.Err())
			return
		}
		var topic any
		if f.media.TopicID > 0 {
			topic = f.media.TopicID
		}
		res, err := a.db.Writer.ExecContext(ctx, `UPDATE downloads SET telegram_media_kind=?, telegram_media_id=?, telegram_media_size=?,
			telegram_mime=COALESCE(telegram_mime, ?), topic_id=COALESCE(topic_id, ?)
			WHERE id=? AND message_id=? AND (telegram_media_id IS NULL OR telegram_media_id='')`,
			nullIfEmpty(f.media.Kind), f.media.MediaID, f.media.Size, nullIfEmpty(f.media.Mime), topic, f.downloadID, f.media.MessageID)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				filled++
			}
		}
	}
	a.broadcastStatsUpdate(ctx)
	a.relinkUpdate(func(j *relinkJob) {
		j.State, j.FinishedAt = "done", time.Now().UnixMilli()
		j.Applied.Filled = filled
		if len(fills) > 0 {
			j.fills, j.Fillable = nil, 0
		}
		for i := range j.entries {
			if id, ok := linked[j.entries[i].DownloadID]; ok {
				e := &j.entries[i]
				v := importMediaView{MessageID: id}
				if m, ok := j.media[e.GroupID][id]; ok {
					v = importMediaView{m.MessageID, m.Date, m.Name, m.Type, m.Size}
				}
				e.Status, e.Message, e.Candidates = "linked", &v, nil
			}
		}
	}, true)
}

func (a *App) handleRelinkCancel(w http.ResponseWriter, _ *http.Request) {
	s := &a.relink
	s.mu.Lock()
	if s.cancel != nil && s.job.running() {
		s.cancel()
	}
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *App) handleRelinkClear(w http.ResponseWriter, _ *http.Request) {
	s := &a.relink
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job.running() {
		writeJSONError(w, 409, "A relink is running; cancel it first")
		return
	}
	s.job, s.cancel = nil, nil
	writeJSON(w, 200, map[string]any{"ok": true})
}
