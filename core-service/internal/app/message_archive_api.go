package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Conversation view and exports of the message archive (#126). Admin only:
// archived chats can hold private conversations.
func registerMessageArchiveRoutes(mux *http.ServeMux, a *App) {
	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	mux.Handle("GET /api/chats/{id}/messages", admin(a.handleArchivedMessages))
	mux.Handle("GET /api/chats/{id}/messages/export", admin(a.handleArchivedExport))
	mux.Handle("GET /api/chats/{id}/messages/{message}/edits", admin(a.handleMessageEdits))
	mux.Handle("GET /api/messages/search", admin(a.handleMessageSearch))
	registerMessageMediaRoutes(mux, a) // #147 per-message media actions
}

type archivedMedia struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"fullPath"`
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	Storage  string `json:"storage,omitempty"`
}

type archivedView struct {
	ID         int             `json:"id"`
	Date       int64           `json:"date"`
	EditDate   int64           `json:"editDate,omitempty"`
	SenderID   string          `json:"senderId,omitempty"`
	SenderName string          `json:"senderName,omitempty"`
	PostAuthor string          `json:"postAuthor,omitempty"`
	Text       string          `json:"text"`
	Entities   json.RawMessage `json:"entities,omitempty"`
	ReplyTo    int             `json:"replyTo,omitempty"`
	Reply      *archivedReply  `json:"reply,omitempty"`
	TopicID    int             `json:"topicId,omitempty"`
	Forward    json.RawMessage `json:"forward,omitempty"`
	GroupedID  int64           `json:"groupedId,omitempty"`
	Service    json.RawMessage `json:"service,omitempty"`
	MediaKind  string          `json:"mediaKind,omitempty"`
	MediaName  string          `json:"mediaName,omitempty"`
	Deleted    bool            `json:"deleted,omitempty"`
	DeletedAt  int64           `json:"deletedAt,omitempty"`
	Media      []archivedMedia `json:"media,omitempty"`
	// Edits counts the earlier texts that are saved; Earlier is only filled
	// for exports and GET …/edits.
	Edits   int            `json:"edits,omitempty"`
	Earlier []archivedText `json:"earlier,omitempty"`
	// TelegramLink is the message's t.me address; empty for chats that have
	// none (basic groups, private chats). Set by the conversation view only.
	TelegramLink string `json:"telegramLink,omitempty"`
}

// archivedText is what a message said until it was edited.
type archivedText struct {
	Date       int64           `json:"date"`
	ReplacedAt int64           `json:"replacedAt"`
	Text       string          `json:"text"`
	Entities   json.RawMessage `json:"entities,omitempty"`
}

type archivedReply struct {
	SenderName string `json:"senderName,omitempty"`
	Text       string `json:"text,omitempty"`
	MediaKind  string `json:"mediaKind,omitempty"`
}

const archivedColumns = `message_id,date,COALESCE(edit_date,0),COALESCE(sender_id,''),COALESCE(sender_name,''),COALESCE(post_author,''),text,COALESCE(entities,''),
	COALESCE(reply_to,0),COALESCE(topic_id,0),COALESCE(forward,''),COALESCE(grouped_id,0),COALESCE(service,''),COALESCE(media_kind,''),COALESCE(media_name,''),COALESCE(deleted_at,0)`

func scanArchived(rows *sql.Rows) (archivedView, error) {
	var v archivedView
	var entities, forward, service string
	err := rows.Scan(&v.ID, &v.Date, &v.EditDate, &v.SenderID, &v.SenderName, &v.PostAuthor, &v.Text, &entities, &v.ReplyTo, &v.TopicID, &forward, &v.GroupedID, &service, &v.MediaKind, &v.MediaName, &v.DeletedAt)
	if entities != "" {
		v.Entities = json.RawMessage(entities)
	}
	if forward != "" {
		v.Forward = json.RawMessage(forward)
	}
	if service != "" {
		v.Service = json.RawMessage(service)
	}
	v.Deleted = v.DeletedAt > 0
	return v, err
}

// archiveSearchWhere matches q against text and sender names: every word, in
// any order, and "quoted phrases" as they are. Words of three or more
// characters use the trigram index; shorter ones fall back to LIKE.
func archiveSearchWhere(q string) (string, []any) {
	var phrases []string
	var short string
	var args []any
	for _, term := range searchTerms(q) {
		if utf8.RuneCountInString(term) >= 3 {
			phrases = append(phrases, `"`+term+`"`)
			continue
		}
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"
		short += ` AND (text LIKE ? ESCAPE '\' OR sender_name LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	if len(phrases) == 0 {
		return short, args
	}
	return ` AND rowid IN (SELECT rowid FROM tgdl_chat_messages_fts WHERE tgdl_chat_messages_fts MATCH ?)` + short, append([]any{strings.Join(phrases, " AND ")}, args...)
}

// archivedPage lists messages of a chat, oldest first. before/after page by
// (date, message_id); archivedAround centres a page on a jump target.
func (a *App) archivedPage(ctx context.Context, groupID string, before, after, limit, topic int, q string) ([]archivedView, bool, bool, error) {
	where, args := archiveFilter(groupID, topic, q)
	order := `DESC`
	cursor := ``
	var cargs []any
	switch {
	case after > 0:
		order = `ASC`
		cursor = ` AND (date, message_id) > (SELECT date, message_id FROM tgdl_chat_messages WHERE group_id=? AND message_id=?)`
		cargs = []any{groupID, after}
	case before > 0:
		cursor = ` AND (date, message_id) < (SELECT date, message_id FROM tgdl_chat_messages WHERE group_id=? AND message_id=?)`
		cargs = []any{groupID, before}
	}
	out, err := a.archivedQuery(ctx, where+cursor, append(args, cargs...), order, limit+1)
	if err != nil {
		return nil, false, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	if order == `DESC` {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	hasOlder, hasNewer := more, before > 0
	if order == `ASC` {
		hasOlder, hasNewer = true, more
	}
	return out, hasOlder, hasNewer, nil
}

// archiveFilter is the WHERE clause shared by every page query: the chat,
// an optional forum topic and an optional search.
func archiveFilter(groupID string, topic int, q string) (string, []any) {
	where := `group_id=?`
	args := []any{groupID}
	if topic > 0 {
		if topic == generalTopicID {
			where += ` AND (topic_id=? OR topic_id IS NULL)`
		} else {
			where += ` AND topic_id=?`
		}
		args = append(args, topic)
	}
	sw, sargs := archiveSearchWhere(q)
	return where + sw, append(args, sargs...)
}

func (a *App) archivedQuery(ctx context.Context, where string, args []any, order string, n int) ([]archivedView, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT `+archivedColumns+` FROM tgdl_chat_messages WHERE `+where+` ORDER BY date `+order+`, message_id `+order+` LIMIT ?`,
		append(args, n)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []archivedView
	for rows.Next() {
		v, err := scanArchived(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// archiveAnchor picks where a jump lands. A message id lands on that
// message (found=false when it was never archived); a unix date lands on
// the first message at or after it; oldest lands on the first message.
type archiveAnchor struct {
	message int
	date    int64
	oldest  bool
}

// archivedAround returns one page centred on the anchor, oldest first, and
// the id of the message the view should highlight (0 when there is none).
func (a *App) archivedAround(ctx context.Context, groupID string, at archiveAnchor, limit, topic int, q string) (list []archivedView, hasOlder, hasNewer bool, anchor int, found bool, err error) {
	where, args := archiveFilter(groupID, topic, q)
	var date int64
	var mid int
	switch {
	case at.message > 0:
		err = a.db.Reader.QueryRowContext(ctx, `SELECT date FROM tgdl_chat_messages WHERE group_id=? AND message_id=?`, groupID, at.message).Scan(&date)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, false, 0, false, nil
		}
		if err != nil {
			return
		}
		mid, found = at.message, true
	case at.oldest:
		date, mid = math.MinInt64, math.MinInt32
	default:
		date, mid = at.date, math.MinInt32
	}
	older, err := a.archivedQuery(ctx, where+` AND (date, message_id) < (?, ?)`, append(append([]any{}, args...), date, mid), `DESC`, limit+1)
	if err != nil {
		return
	}
	newer, err := a.archivedQuery(ctx, where+` AND (date, message_id) >= (?, ?)`, append(append([]any{}, args...), date, mid), `ASC`, limit+1)
	if err != nil {
		return
	}
	// Half the page before the target and half from it on; a short side
	// gives its room to the other so the page stays full near either end.
	takeOld := min(len(older), limit/2)
	takeNew := min(len(newer), limit-takeOld)
	takeOld = min(len(older), limit-takeNew)
	hasOlder, hasNewer = len(older) > takeOld, len(newer) > takeNew
	for i := takeOld - 1; i >= 0; i-- {
		list = append(list, older[i])
	}
	list = append(list, newer[:takeNew]...)
	switch {
	case found:
		anchor = at.message
	case takeNew > 0:
		anchor = newer[0].ID
	case takeOld > 0:
		// A date after the newest message lands on the newest one.
		anchor = older[0].ID
	}
	return list, hasOlder, hasNewer, anchor, found, nil
}

// attachArchiveDetails adds the downloaded media and the replied-to message
// to each message.
func (a *App) attachArchiveDetails(ctx context.Context, groupID string, list []archivedView) error {
	if len(list) == 0 {
		return nil
	}
	index := map[int]int{}
	ids := make([]any, 0, len(list)+1)
	ids = append(ids, groupID)
	marks := make([]string, 0, len(list))
	replies := map[int]bool{}
	for i, v := range list {
		index[v.ID] = i
		ids = append(ids, v.ID)
		marks = append(marks, "?")
		if v.ReplyTo > 0 {
			replies[v.ReplyTo] = true
		}
	}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id,message_id,COALESCE(file_name,''),COALESCE(file_path,archive_path,''),COALESCE(file_type,''),COALESCE(file_size,0),COALESCE(group_name,''),
		CASE WHEN file_path IS NOT NULL AND file_path<>'' THEN '' WHEN archive_location IS NOT NULL THEN 'archived' ELSE 'missing' END
		FROM downloads WHERE group_id=? AND message_id IN (`+strings.Join(marks, ",")+`) ORDER BY id`, ids...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var m archivedMedia
		var messageID int
		var fileType, groupName string
		if err := rows.Scan(&m.ID, &messageID, &m.Name, &m.FullPath, &fileType, &m.Size, &groupName, &m.Storage); err != nil {
			rows.Close()
			return err
		}
		m.Type = galleryFolder(fileType)
		m.FullPath = strings.ReplaceAll(m.FullPath, "\\", "/")
		if m.FullPath != "" && !strings.Contains(m.FullPath, "/") {
			// Filename-only legacy rows live in the chat's type folder, as in
			// the gallery.
			m.FullPath = galleryGroupFolder(groupName) + "/" + m.Type + "/" + m.Name
		}
		if i, ok := index[messageID]; ok {
			list[i].Media = append(list[i].Media, m)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	edits, err := a.db.Reader.QueryContext(ctx, `SELECT message_id,COUNT(*) FROM tgdl_message_edits WHERE group_id=? AND message_id IN (`+strings.Join(marks, ",")+`) GROUP BY message_id`, ids...)
	if err != nil {
		return err
	}
	for edits.Next() {
		var messageID, n int
		if err := edits.Scan(&messageID, &n); err != nil {
			edits.Close()
			return err
		}
		if i, ok := index[messageID]; ok {
			list[i].Edits = n
		}
	}
	edits.Close()
	if err := edits.Err(); err != nil {
		return err
	}
	if len(replies) == 0 {
		return nil
	}
	rargs := []any{groupID}
	rmarks := make([]string, 0, len(replies))
	for id := range replies {
		rargs = append(rargs, id)
		rmarks = append(rmarks, "?")
	}
	rrows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id,COALESCE(sender_name,''),text,COALESCE(media_kind,'') FROM tgdl_chat_messages WHERE group_id=? AND message_id IN (`+strings.Join(rmarks, ",")+`)`, rargs...)
	if err != nil {
		return err
	}
	defer rrows.Close()
	found := map[int]archivedReply{}
	for rrows.Next() {
		var id int
		var r archivedReply
		if err := rrows.Scan(&id, &r.SenderName, &r.Text, &r.MediaKind); err != nil {
			return err
		}
		if utf8.RuneCountInString(r.Text) > 140 {
			r.Text = string([]rune(r.Text)[:140]) + "…"
		}
		found[id] = r
	}
	for i := range list {
		if r, ok := found[list[i].ReplyTo]; ok {
			list[i].Reply = &r
		}
	}
	return rrows.Err()
}

func (a *App) archiveTopics(ctx context.Context, groupID string) []map[string]any {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT topic_id, MAX(name) FROM (
		SELECT topic_id, json_extract(service,'$.title') AS name FROM tgdl_chat_messages WHERE group_id=? AND topic_id IS NOT NULL AND service IS NOT NULL AND json_extract(service,'$.a') IN ('topic_create','topic_edit')
		UNION ALL SELECT topic_id, topic_name FROM downloads WHERE group_id=? AND topic_id IS NOT NULL AND topic_name IS NOT NULL
		UNION ALL SELECT DISTINCT topic_id, NULL FROM tgdl_chat_messages WHERE group_id=? AND topic_id IS NOT NULL
	) GROUP BY topic_id ORDER BY topic_id`, groupID, groupID, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id int64
		var name sql.NullString
		if rows.Scan(&id, &name) == nil {
			out = append(out, map[string]any{"id": id, "name": name.String})
		}
	}
	return out
}

func archiveQueryInt(r *http.Request, key string, def, lo, hi int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil {
		return def
	}
	return max(lo, min(hi, n))
}

func (a *App) handleArchivedMessages(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	limit := archiveQueryInt(r, "limit", 60, 1, 200)
	before := archiveQueryInt(r, "before", 0, 0, math.MaxInt32)
	after := archiveQueryInt(r, "after", 0, 0, math.MaxInt32)
	topic := archiveQueryInt(r, "topic", 0, 0, math.MaxInt32)
	q := r.URL.Query().Get("q")
	at := archiveAnchor{
		message: archiveQueryInt(r, "around", 0, 0, math.MaxInt32),
		oldest:  r.URL.Query().Get("oldest") == "1",
	}
	if d := r.URL.Query().Get("date"); d != "" {
		n, perr := strconv.ParseInt(d, 10, 64)
		if perr != nil {
			writeJSONError(w, http.StatusBadRequest, "date must be unix seconds")
			return
		}
		at.date = n
	}
	var (
		list               []archivedView
		hasOlder, hasNewer bool
		jump               map[string]any
		firstUnseen        int
	)
	// Before the page, so that nothing in it counts as shown that came later.
	cursor, err := a.currentUnseenCursor(r.Context(), a.db.Reader)
	if err == nil && before == 0 && after == 0 {
		firstUnseen, err = a.firstUnseen(r.Context(), groupID)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message archive query failed")
		return
	}
	if r.URL.Query().Get("unseen") == "1" {
		at = archiveAnchor{message: firstUnseen}
	}
	if at.message > 0 || at.oldest || at.date != 0 {
		var anchor int
		var found bool
		list, hasOlder, hasNewer, anchor, found, err = a.archivedAround(r.Context(), groupID, at, limit, topic, q)
		jump = map[string]any{"anchor": anchor, "found": found || at.message == 0}
	} else {
		list, hasOlder, hasNewer, err = a.archivedPage(r.Context(), groupID, before, after, limit, topic, q)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message archive query failed")
		return
	}
	if err := a.attachArchiveDetails(r.Context(), groupID, list); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message archive query failed")
		return
	}
	var total, deleted int64
	var first, last sql.NullInt64
	_ = a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*), COUNT(deleted_at), MIN(date), MAX(date) FROM tgdl_chat_messages WHERE group_id=?`, groupID).Scan(&total, &deleted, &first, &last)
	cfg, _ := a.config.Load(r.Context())
	if list == nil {
		list = []archivedView{}
	}
	username := chatUsername(cfg, groupID)
	for i := range list {
		if len(list[i].Service) == 0 && list[i].ID < exportOldID {
			list[i].TelegramLink = telegramMessageLink(groupID, username, int64(list[i].ID), int64(list[i].TopicID))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": list, "hasOlder": hasOlder, "hasNewer": hasNewer,
		"total": total, "deleted": deleted, "firstDate": first.Int64, "lastDate": last.Int64,
		"enabled": archiveMessagesOn(cfg, groupID), "topics": a.archiveTopics(r.Context(), groupID),
		"jump": jump, "firstUnseen": firstUnseen, "cursor": cursor,
	})
}

// earlierTexts are the texts a message had before its edits, oldest first.
func (a *App) earlierTexts(ctx context.Context, groupID string, messageID int) ([]archivedText, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT date,replaced_at,text,COALESCE(entities,'') FROM tgdl_message_edits WHERE group_id=? AND message_id=? ORDER BY id`, groupID, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []archivedText{}
	for rows.Next() {
		var v archivedText
		var entities string
		if err := rows.Scan(&v.Date, &v.ReplacedAt, &v.Text, &entities); err != nil {
			return nil, err
		}
		if entities != "" {
			v.Entities = json.RawMessage(entities)
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// handleMessageEdits answers with every text a message had, oldest first; the
// last one is what it says now.
func (a *App) handleMessageEdits(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.Atoi(r.PathValue("message"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "no such message")
		return
	}
	list, err := a.archivedQuery(r.Context(), `group_id=? AND message_id=?`, []any{groupID, id}, `ASC`, 1)
	if err == nil && len(list) == 0 {
		writeJSONError(w, http.StatusNotFound, "no such message")
		return
	}
	var texts []archivedText
	if err == nil {
		texts, err = a.earlierTexts(r.Context(), groupID, id)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message archive query failed")
		return
	}
	now := list[0]
	date := now.EditDate
	if date == 0 {
		date = now.Date
	}
	writeJSON(w, http.StatusOK, map[string]any{"texts": append(texts, archivedText{Date: date, Text: now.Text, Entities: now.Entities})})
}

// handleArchivedExport streams the whole archive of a chat as JSON or as one
// self-contained HTML page (text only; media are listed by name and path
// inside the downloads folder).
func (a *App) handleArchivedExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	groupID := strings.TrimSpace(r.PathValue("id"))
	format := r.URL.Query().Get("format")
	if format != "html" {
		format = "json"
	}
	cfg, _ := a.config.Load(ctx)
	chatName := groupID
	if g := configuredGroups(cfg)[groupID]; g != nil && toString(g["name"]) != "" {
		chatName = toString(g["name"])
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	safe := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, chatName)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="messages-%s-%s.%s"; filename*=UTF-8''%s`, strings.ReplaceAll(groupID, `"`, ""), stamp, format,
		urlPathEscape(fmt.Sprintf("%s-%s.%s", safe, stamp, format))))
	w.Header().Set("Cache-Control", "no-store")
	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	// Pages of 500 keep memory flat for very long chats.
	writeHead := func() {
		if format == "json" {
			head, _ := json.Marshal(map[string]any{"chat": map[string]any{"id": groupID, "name": chatName}, "exportedAt": time.Now().UTC().Format(time.RFC3339)})
			_, _ = w.Write(head[:len(head)-1])
			_, _ = w.Write([]byte(`,"messages":[`))
			return
		}
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>
body{font:15px/1.45 system-ui,sans-serif;max-width:820px;margin:0 auto;padding:16px;background:#f4f6f8;color:#1c1f23}
.m{background:#fff;border-radius:10px;padding:8px 12px;margin:6px 0;box-shadow:0 1px 2px #0001}.m.svc{background:none;box-shadow:none;text-align:center;color:#667;font-size:13px}
.h{font-size:12px;color:#667;margin-bottom:2px}.n{font-weight:600;color:#2a6ebb}.t{white-space:pre-wrap;word-wrap:break-word}.del{opacity:.7;border-left:3px solid #d55}
.f,.r{font-size:12px;color:#556;border-left:2px solid #9bd;padding-left:6px;margin:2px 0}.media{font-size:12px;color:#365}.e{font-size:13px;color:#556;margin-top:4px}code{background:#eef}
</style></head><body><h1>%s</h1><p>%s</p>`, html.EscapeString(chatName), html.EscapeString(chatName), html.EscapeString("Exported "+time.Now().UTC().Format("2006-01-02 15:04 UTC")))
	}
	writeHead()
	first := true
	before := 0
	// Oldest first: walk with after-cursors from the start.
	after := 0
	for {
		var list []archivedView
		var err error
		if after == 0 {
			list, err = a.archivedOldest(ctx, groupID, 500)
		} else {
			list, _, _, err = a.archivedPage(ctx, groupID, before, after, 500, 0, "")
		}
		if err != nil || len(list) == 0 {
			break
		}
		if err := a.attachArchiveDetails(ctx, groupID, list); err != nil {
			break
		}
		for _, v := range list {
			if v.Edits > 0 {
				if v.Earlier, err = a.earlierTexts(ctx, groupID, v.ID); err != nil {
					a.logf("message export: %v", err)
				}
			}
			if format == "json" {
				b, _ := json.Marshal(v)
				if !first {
					_, _ = w.Write([]byte(","))
				}
				_, _ = w.Write(b)
			} else {
				_, _ = w.Write([]byte(archivedHTML(v)))
			}
			first = false
		}
		after = list[len(list)-1].ID
		if len(list) < 500 {
			break
		}
	}
	if format == "json" {
		_, _ = w.Write([]byte("]}\n"))
	} else {
		_, _ = w.Write([]byte("</body></html>\n"))
	}
}

func (a *App) archivedOldest(ctx context.Context, groupID string, limit int) ([]archivedView, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT `+archivedColumns+` FROM tgdl_chat_messages WHERE group_id=? ORDER BY date, message_id LIMIT ?`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []archivedView
	for rows.Next() {
		v, err := scanArchived(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func urlPathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func archivedHTML(v archivedView) string {
	when := time.Unix(v.Date, 0).UTC().Format("2006-01-02 15:04")
	if len(v.Service) > 0 {
		var s map[string]any
		_ = json.Unmarshal(v.Service, &s)
		label := toString(s["a"])
		if t := toString(s["title"]); t != "" {
			label += ": " + t
		}
		return fmt.Sprintf(`<div class="m svc" id="m%d">%s · %s %s</div>`, v.ID, html.EscapeString(when), html.EscapeString(v.SenderName), html.EscapeString(label))
	}
	var b strings.Builder
	cls := "m"
	if v.Deleted {
		cls += " del"
	}
	fmt.Fprintf(&b, `<div class="%s" id="m%d"><div class="h"><span class="n">%s</span> · %s · #%d`, cls, v.ID, html.EscapeString(firstNonEmpty(v.SenderName, v.PostAuthor, v.SenderID)), html.EscapeString(when), v.ID)
	if v.EditDate > 0 {
		b.WriteString(" · edited")
	}
	if v.Deleted {
		b.WriteString(" · deleted on Telegram")
	}
	b.WriteString(`</div>`)
	if len(v.Forward) > 0 {
		var f map[string]any
		_ = json.Unmarshal(v.Forward, &f)
		fmt.Fprintf(&b, `<div class="f">Forwarded from %s</div>`, html.EscapeString(firstNonEmpty(toString(f["name"]), toString(f["id"]))))
	}
	if v.Reply != nil {
		fmt.Fprintf(&b, `<div class="r"><a href="#m%d">%s</a>: %s</div>`, v.ReplyTo, html.EscapeString(v.Reply.SenderName), html.EscapeString(v.Reply.Text))
	}
	if v.Text != "" {
		fmt.Fprintf(&b, `<div class="t">%s</div>`, html.EscapeString(v.Text))
	}
	if len(v.Earlier) > 0 {
		fmt.Fprintf(&b, `<details class="e"><summary>Earlier texts (%d)</summary>`, len(v.Earlier))
		for _, old := range v.Earlier {
			fmt.Fprintf(&b, `<div class="h">until %s</div><div class="t">%s</div>`, html.EscapeString(time.Unix(old.ReplacedAt, 0).UTC().Format("2006-01-02 15:04")), html.EscapeString(old.Text))
		}
		b.WriteString(`</details>`)
	}
	for _, m := range v.Media {
		fmt.Fprintf(&b, `<div class="media">📎 %s <code>%s</code></div>`, html.EscapeString(m.Name), html.EscapeString(m.FullPath))
	}
	if len(v.Media) == 0 && v.MediaKind != "" {
		fmt.Fprintf(&b, `<div class="media">[%s] %s</div>`, html.EscapeString(v.MediaKind), html.EscapeString(v.MediaName))
	}
	b.WriteString(`</div>`)
	return b.String()
}
