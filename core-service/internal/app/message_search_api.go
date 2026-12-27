package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
)

// Search over the saved messages of every chat and over what is said in
// their videos and voice messages (#/search). Admin only, like the
// conversations themselves.

const (
	searchMinRunes     = 2 // Chinese words are often two characters
	searchSnippetRunes = 240
	searchSnippetLead  = 60
)

type foundMessage struct {
	GroupID    string `json:"groupId"`
	ID         int    `json:"id"`
	Date       int64  `json:"date"`
	SenderID   string `json:"senderId,omitempty"`
	SenderName string `json:"senderName,omitempty"`
	Snippet    string `json:"snippet"`
	MediaKind  string `json:"mediaKind,omitempty"`
	MediaName  string `json:"mediaName,omitempty"`
	FileID     int64  `json:"fileId,omitempty"` // a downloaded photo or video
	FileType   string `json:"fileType,omitempty"`
	Deleted    bool   `json:"deleted,omitempty"`
	// With show=edited or show=deleted: when that was, and what an edited
	// message said before.
	ChangedAt int64  `json:"changedAt,omitempty"`
	Earlier   string `json:"earlier,omitempty"`
	// Set when the words are spoken in the file, not written.
	Speech  bool   `json:"speech,omitempty"`
	At      int64  `json:"at,omitempty"`      // milliseconds into the file
	Path    string `json:"path,omitempty"`    // for the viewer; empty: no file
	Size    int64  `json:"size,omitempty"`    // bytes
	Archive bool   `json:"archive,omitempty"` // the message itself is saved too
	row     int64
	sort    int64
}

// searchShow is what a search is limited to. order is the date the results
// are sorted by.
type searchShow struct{ order, where string }

// The newest change first: what was edited or deleted lately is what somebody
// looks for here, not the newest message.
var searchShows = map[string]searchShow{
	"": {order: `date`},
	"edited": {
		order: `(SELECT MAX(e.replaced_at) FROM tgdl_message_edits e WHERE e.group_id=tgdl_chat_messages.group_id AND e.message_id=tgdl_chat_messages.message_id)`,
		where: ` AND (group_id,message_id) IN (SELECT group_id,message_id FROM tgdl_message_edits)`,
	},
	"deleted": {order: `(deleted_at/1000)`, where: ` AND deleted_at IS NOT NULL`},
}

// editedSearchWhere also finds words that were edited away. The edited
// messages are few enough to look through.
func editedSearchWhere(terms []string) (string, []any) {
	where, args := "", []any{}
	for _, term := range terms {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"
		where += ` AND (text LIKE ? ESCAPE '\' OR sender_name LIKE ? ESCAPE '\' OR EXISTS(SELECT 1 FROM tgdl_message_edits e
			WHERE e.group_id=tgdl_chat_messages.group_id AND e.message_id=tgdl_chat_messages.message_id AND e.text LIKE ? ESCAPE '\'))`
		args = append(args, like, like, like)
	}
	return where, args
}

type foundChat struct {
	GroupID string `json:"groupId"`
	Count   int64  `json:"count"`
}

// searchTerms splits a query into words and "exact phrases".
func searchTerms(q string) []string {
	var terms []string
	for i, part := range strings.Split(q, `"`) {
		if i%2 == 1 && strings.TrimSpace(part) != "" {
			terms = append(terms, strings.TrimSpace(part))
		} else if i%2 == 0 {
			terms = append(terms, strings.Fields(part)...)
		}
	}
	return terms
}

// searchSnippet is the part of a message around the first term found in it,
// on one line.
func searchSnippet(text string, terms []string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= searchSnippetRunes {
		return string(runes)
	}
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	haystack, first := string(lower), -1
	for _, term := range terms {
		if at := strings.Index(haystack, strings.ToLower(term)); at >= 0 && (first < 0 || at < first) {
			first = at
		}
	}
	start := 0
	if first > 0 {
		start = max(0, utf8.RuneCountInString(haystack[:first])-searchSnippetLead)
	}
	start = min(start, len(runes)-searchSnippetRunes)
	end := start + searchSnippetRunes
	// Do not cut off a mark from the letter it belongs to.
	for start > 0 && unicode.Is(unicode.M, runes[start]) {
		start--
	}
	for end < len(runes) && unicode.Is(unicode.M, runes[end]) {
		end++
	}
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

func (a *App) handleMessageSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	terms := searchTerms(q)
	longest := 0
	for _, term := range terms {
		longest = max(longest, utf8.RuneCountInString(term))
	}
	kind := query.Get("show")
	show, ok := searchShows[kind]
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "show must be edited or deleted")
		return
	}
	// Changes can be listed without a word to look for.
	if longest < searchMinRunes && (kind == "" || q != "") || len(q) > 1000 {
		writeJSONError(w, http.StatusBadRequest, "search for 2 to 300 characters")
		return
	}
	limit := archiveQueryInt(r, "limit", 40, 1, 100)
	search, args := archiveSearchWhere(q)
	if kind == "edited" {
		search, args = editedSearchWhere(terms)
	}
	where := `service IS NULL` + show.where + search
	spokenSearch, spokenArgs := spokenSearchWhere(terms)
	spoken := `t.text<>''` + spokenSearch
	if kind != "" {
		spoken += ` AND 0`
	}
	for _, bound := range []struct{ key, sql string }{{"from", " AND date>=?"}, {"to", " AND date<?"}} {
		value := query.Get(bound.key)
		if value == "" {
			continue
		}
		at, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, bound.key+" must be unix seconds")
			return
		}
		where += bound.sql
		args = append(args, at)
		spoken += strings.Replace(bound.sql, "date", "t.date", 1)
		spokenArgs = append(spokenArgs, at)
	}
	answer := map[string]any{"terms": terms}
	cursor := query.Get("before")
	if cursor == "" {
		// Hits per chat, whichever chat is picked: the page offers them as
		// filters. Later pages do not need them again.
		chats, err := a.foundChats(r.Context(), where, args, spoken, spokenArgs)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "message search failed")
			return
		}
		total := int64(0)
		for _, chat := range chats {
			total += chat.Count
		}
		answer["chats"], answer["total"] = chats, total
		if total == 0 {
			var any bool
			_ = a.db.Reader.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM tgdl_chat_messages) OR EXISTS(SELECT 1 FROM tgdl_transcripts WHERE text<>'')`).Scan(&any)
			answer["archived"] = any
		}
	} else {
		// "date_row" after a message, "date_row_s" after a spoken one; at the
		// same second messages come first.
		position, isSpoken := strings.CutSuffix(cursor, "_s")
		date, row, ok := strings.Cut(position, "_")
		at, err1 := strconv.ParseInt(date, 10, 64)
		id, err2 := strconv.ParseInt(row, 10, 64)
		if !ok || err1 != nil || err2 != nil {
			writeJSONError(w, http.StatusBadRequest, "before is not a page of this search")
			return
		}
		where += ` AND (` + show.order + `, rowid) < (?, ?)`
		spoken += ` AND (t.date, t.download_id) < (?, ?)`
		if isSpoken {
			args, spokenArgs = append(args, at, 0), append(spokenArgs, at, id)
		} else {
			args, spokenArgs = append(args, at, id), append(spokenArgs, at+1, 0)
		}
	}
	if chat := strings.TrimSpace(query.Get("chat")); chat != "" {
		where += ` AND group_id=?`
		args = append(args, chat)
		spoken += ` AND d.group_id=?`
		spokenArgs = append(spokenArgs, chat)
	}
	found, next, err := a.foundPage(r.Context(), kind, where, args, spoken, spokenArgs, limit, terms)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message search failed")
		return
	}
	answer["messages"], answer["next"] = found, next
	writeJSON(w, http.StatusOK, answer)
}

func (a *App) foundChats(ctx context.Context, where string, args []any, spoken string, spokenArgs []any) ([]foundChat, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT group_id,COUNT(*) AS n FROM (
		SELECT group_id FROM tgdl_chat_messages WHERE `+where+`
		UNION ALL SELECT d.group_id FROM tgdl_transcripts t JOIN downloads d ON d.id=t.download_id WHERE `+spoken+`
		) GROUP BY group_id ORDER BY n DESC,group_id`, append(append([]any{}, args...), spokenArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chats := []foundChat{}
	for rows.Next() {
		var chat foundChat
		if err := rows.Scan(&chat.GroupID, &chat.Count); err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}

// spokenSearchWhere is archiveSearchWhere for the transcripts.
func spokenSearchWhere(terms []string) (string, []any) {
	var phrases []string
	var short string
	var args []any
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= 3 {
			phrases = append(phrases, `"`+term+`"`)
			continue
		}
		short += ` AND t.text LIKE ? ESCAPE '\'`
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term)+"%")
	}
	if len(phrases) == 0 {
		return short, args
	}
	return ` AND t.download_id IN (SELECT rowid FROM tgdl_transcripts_fts WHERE tgdl_transcripts_fts MATCH ?)` + short, append([]any{strings.Join(phrases, " AND ")}, args...)
}

// foundPage returns one page of written and spoken hits, newest first, and
// where the next starts.
func (a *App) foundPage(ctx context.Context, kind, where string, args []any, spoken string, spokenArgs []any, limit int, terms []string) ([]foundMessage, string, error) {
	written, err := a.foundMessages(ctx, kind, where, args, limit+1, terms)
	if err != nil {
		return nil, "", err
	}
	said, err := a.foundSpeech(ctx, spoken, spokenArgs, limit+1, terms)
	if err != nil {
		return nil, "", err
	}
	list := make([]foundMessage, 0, limit)
	for len(list) < limit && len(written)+len(said) > 0 {
		if len(said) == 0 || len(written) > 0 && written[0].Date >= said[0].Date {
			list, written = append(list, written[0]), written[1:]
		} else {
			list, said = append(list, said[0]), said[1:]
		}
	}
	if len(written)+len(said) == 0 {
		return list, "", nil
	}
	last := list[len(list)-1]
	next := strconv.FormatInt(last.sort, 10) + "_" + strconv.FormatInt(last.row, 10)
	if last.Speech {
		next += "_s"
	}
	return list, next, nil
}

func (a *App) foundMessages(ctx context.Context, kind, where string, args []any, limit int, terms []string) ([]foundMessage, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT m.at,m.group_id,m.message_id,m.date,m.sender_id,m.sender_name,m.text,m.media_kind,m.media_name,m.deleted,COALESCE(d.id,0),COALESCE(d.file_type,''),m.sort,
			CASE WHEN ? THEN COALESCE((SELECT e.text FROM tgdl_message_edits e WHERE e.group_id=m.group_id AND e.message_id=m.message_id ORDER BY e.id DESC LIMIT 1),'') ELSE '' END
		FROM (SELECT rowid AS at,`+searchShows[kind].order+` AS sort,group_id,message_id,date,COALESCE(sender_id,'') AS sender_id,COALESCE(NULLIF(sender_name,''),post_author,'') AS sender_name,text,
			COALESCE(media_kind,'') AS media_kind,COALESCE(media_name,'') AS media_name,deleted_at IS NOT NULL AS deleted
			FROM tgdl_chat_messages WHERE `+where+` ORDER BY sort DESC, rowid DESC LIMIT ?) m
		LEFT JOIN downloads d ON d.group_id=m.group_id AND d.message_id=m.message_id AND d.file_path<>'' AND d.file_type IN ('photo','video')
		ORDER BY m.sort DESC, m.at DESC`, append(append([]any{kind == "edited"}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []foundMessage
	for rows.Next() {
		var m foundMessage
		var text, fileType, earlier string
		if err := rows.Scan(&m.row, &m.GroupID, &m.ID, &m.Date, &m.SenderID, &m.SenderName, &text, &m.MediaKind, &m.MediaName, &m.Deleted, &m.FileID, &fileType, &m.sort, &earlier); err != nil {
			return nil, err
		}
		if m.FileID > 0 {
			m.FileType = galleryFolder(fileType)
		}
		m.Snippet = searchSnippet(text, terms)
		if kind != "" {
			m.ChangedAt, m.Earlier = m.sort, searchSnippet(earlier, terms)
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (a *App) foundSpeech(ctx context.Context, where string, args []any, limit int, terms []string) ([]foundMessage, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT t.download_id,d.group_id,d.message_id,t.date,t.text,t.segments,COALESCE(d.file_name,''),COALESCE(d.file_type,''),COALESCE(d.group_name,''),COALESCE(d.file_size,0),
			COALESCE(NULLIF(d.file_path,''),d.archive_path,''),COALESCE(m.sender_id,''),COALESCE(NULLIF(m.sender_name,''),m.post_author,''),m.message_id IS NOT NULL,m.deleted_at IS NOT NULL
		FROM tgdl_transcripts t JOIN downloads d ON d.id=t.download_id LEFT JOIN tgdl_chat_messages m ON m.group_id=d.group_id AND m.message_id=d.message_id
		WHERE `+where+` ORDER BY t.date DESC, t.download_id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []foundMessage
	for rows.Next() {
		m := foundMessage{Speech: true}
		var text, segments, fileType, groupName string
		if err := rows.Scan(&m.row, &m.GroupID, &m.ID, &m.Date, &text, &segments, &m.MediaName, &fileType, &groupName, &m.Size, &m.Path, &m.SenderID, &m.SenderName, &m.Archive, &m.Deleted); err != nil {
			return nil, err
		}
		m.sort = m.Date
		m.FileID, m.FileType, m.MediaKind = m.row, galleryFolder(fileType), fileType
		m.Path = strings.ReplaceAll(m.Path, "\\", "/")
		if m.Path != "" && !strings.Contains(m.Path, "/") {
			m.Path = galleryGroupFolder(groupName) + "/" + m.FileType + "/" + m.MediaName // as in the gallery
		}
		m.Snippet, m.At = spokenSnippet(text, segments, terms)
		list = append(list, m)
	}
	return list, rows.Err()
}

// spokenSnippet starts at the segment with the first term and says when that
// is. A phrase that runs over two segments is found by its first word.
func spokenSnippet(text, raw string, terms []string) (string, int64) {
	var segments []asr.Segment
	if json.Unmarshal([]byte(raw), &segments) != nil || len(segments) == 0 {
		return searchSnippet(text, terms), 0
	}
	find := func(terms []string) int {
		for i, segment := range segments {
			lower := strings.ToLower(segment.Text)
			for _, term := range terms {
				if strings.Contains(lower, strings.ToLower(term)) {
					return i
				}
			}
		}
		return -1
	}
	hit := find(terms)
	if hit < 0 {
		var words []string
		for _, term := range terms {
			words = append(words, strings.Fields(term)...)
		}
		hit = max(0, find(words))
	}
	var from strings.Builder
	for _, segment := range segments[hit:] {
		if from.Len() > 0 {
			from.WriteByte(' ')
		}
		from.WriteString(segment.Text)
		if from.Len() > 4*searchSnippetRunes {
			break
		}
	}
	return searchSnippet(from.String(), terms), segments[hit].Start
}
