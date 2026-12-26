package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Search over the saved messages of every chat (#/search). Admin only, like
// the conversations themselves.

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
	if longest < searchMinRunes || len(q) > 1000 {
		writeJSONError(w, http.StatusBadRequest, "search for 2 to 300 characters")
		return
	}
	limit := archiveQueryInt(r, "limit", 40, 1, 100)
	search, args := archiveSearchWhere(q)
	where := `service IS NULL` + search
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
	}
	answer := map[string]any{"terms": terms}
	cursor := query.Get("before")
	if cursor == "" {
		// Hits per chat, whichever chat is picked: the page offers them as
		// filters. Later pages do not need them again.
		chats, err := a.foundChats(r.Context(), where, args)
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
			_ = a.db.Reader.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM tgdl_chat_messages)`).Scan(&any)
			answer["archived"] = any
		}
	} else {
		date, row, ok := strings.Cut(cursor, "_")
		at, err1 := strconv.ParseInt(date, 10, 64)
		id, err2 := strconv.ParseInt(row, 10, 64)
		if !ok || err1 != nil || err2 != nil {
			writeJSONError(w, http.StatusBadRequest, "before is not a page of this search")
			return
		}
		where += ` AND (date, rowid) < (?, ?)`
		args = append(args, at, id)
	}
	if chat := strings.TrimSpace(query.Get("chat")); chat != "" {
		where += ` AND group_id=?`
		args = append(args, chat)
	}
	found, next, err := a.foundMessages(r.Context(), where, args, limit, terms)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "message search failed")
		return
	}
	answer["messages"], answer["next"] = found, next
	writeJSON(w, http.StatusOK, answer)
}

func (a *App) foundChats(ctx context.Context, where string, args []any) ([]foundChat, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT group_id,COUNT(*) AS n FROM tgdl_chat_messages WHERE `+where+` GROUP BY group_id ORDER BY n DESC,group_id`, args...)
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

// foundMessages returns one page, newest first, and where the next starts.
func (a *App) foundMessages(ctx context.Context, where string, args []any, limit int, terms []string) ([]foundMessage, string, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT m.at,m.group_id,m.message_id,m.date,m.sender_id,m.sender_name,m.text,m.media_kind,m.media_name,m.deleted,COALESCE(d.id,0),COALESCE(d.file_type,'')
		FROM (SELECT rowid AS at,group_id,message_id,date,COALESCE(sender_id,'') AS sender_id,COALESCE(NULLIF(sender_name,''),post_author,'') AS sender_name,text,
			COALESCE(media_kind,'') AS media_kind,COALESCE(media_name,'') AS media_name,deleted_at IS NOT NULL AS deleted
			FROM tgdl_chat_messages WHERE `+where+` ORDER BY date DESC, rowid DESC LIMIT ?) m
		LEFT JOIN downloads d ON d.group_id=m.group_id AND d.message_id=m.message_id AND d.file_path<>'' AND d.file_type IN ('photo','video')
		ORDER BY m.date DESC, m.at DESC`, append(args, limit+1)...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	list, next := []foundMessage{}, ""
	var row, lastRow int64
	for rows.Next() {
		var m foundMessage
		var text, fileType string
		if err := rows.Scan(&row, &m.GroupID, &m.ID, &m.Date, &m.SenderID, &m.SenderName, &text, &m.MediaKind, &m.MediaName, &m.Deleted, &m.FileID, &fileType); err != nil {
			return nil, "", err
		}
		if len(list) == limit {
			next = strconv.FormatInt(list[limit-1].Date, 10) + "_" + strconv.FormatInt(lastRow, 10)
			break
		}
		if m.FileID > 0 {
			m.FileType = galleryFolder(fileType)
		}
		m.Snippet, lastRow = searchSnippet(text, terms), row
		list = append(list, m)
	}
	return list, next, rows.Err()
}
