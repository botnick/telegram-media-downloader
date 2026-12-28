package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// Albums: files a person put together, or a saved search that is always up to
// date. Hashtags written on Telegram work like albums nobody has to make.

// albumSearch is what a saved search remembers; it has the names the library
// lists use.
type albumSearch struct {
	Q       string `json:"q,omitempty"`
	Type    string `json:"type,omitempty"`
	GroupID string `json:"groupId,omitempty"`
	Tag     string `json:"tag,omitempty"`
	// Who is in the picture. Q begins with the name, too: versions before 3.71
	// only know that, and would show every file without it.
	Person string `json:"person,omitempty"`
}

// words is what is searched for beside the person.
func (s *albumSearch) words() string {
	if s.Person == "" {
		return s.Q
	}
	return strings.TrimSpace(strings.TrimPrefix(s.Q, s.Person))
}

func registerAlbumRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/albums", a.requireSession(http.HandlerFunc(a.handleAlbums)))
	mux.Handle("GET /api/albums/hashtags", a.requireSession(http.HandlerFunc(a.handleHashtags)))
	mux.Handle("GET /api/albums/{id}", a.requireSession(http.HandlerFunc(a.handleAlbum)))
	mux.Handle("POST /api/albums", a.requireAdmin(http.HandlerFunc(a.handleAlbumCreate)))
	mux.Handle("POST /api/albums/containing", a.requireAdmin(http.HandlerFunc(a.handleAlbumsContaining)))
	mux.Handle("PATCH /api/albums/{id}", a.requireAdmin(http.HandlerFunc(a.handleAlbumRename)))
	mux.Handle("DELETE /api/albums/{id}", a.requireAdmin(http.HandlerFunc(a.handleAlbumDelete)))
	mux.Handle("POST /api/albums/{id}/files", a.requireAdmin(http.HandlerFunc(a.handleAlbumFiles)))
}

var errNoAlbum = errors.New("no such album")

func (a *App) handleAlbums(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT id,name,search,
		(SELECT COUNT(*) FROM tgdl_album_files WHERE album_id=a.id),
		(SELECT f.download_id FROM tgdl_album_files f JOIN downloads d ON d.id=f.download_id WHERE f.album_id=a.id
			ORDER BY d.file_type IN ('photo','video') DESC, d.created_at DESC, d.id DESC LIMIT 1)
		FROM tgdl_albums a ORDER BY name COLLATE NOCASE`)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, count int64
		var name string
		var search sql.NullString
		var cover sql.NullInt64
		if err := rows.Scan(&id, &name, &search, &count, &cover); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
			return
		}
		item := map[string]any{"id": id, "name": name, "count": count, "cover": nullableInt(cover)}
		if search.Valid {
			item["search"] = json.RawMessage(search.String)
		}
		out = append(out, item)
	}
	if err := rows.Close(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
		return
	}
	for _, item := range out {
		if item["search"] == nil {
			continue
		}
		files, total, err := a.queryGalleryFiles(r, galleryQuery{album: item["id"].(int64), limit: 1})
		if err != nil && !errors.Is(err, errNoAlbum) {
			writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
			return
		}
		item["count"] = total
		if len(files) > 0 {
			item["cover"] = files[0]["id"]
		}
	}
	gone, err := a.goneAlbum(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
		return
	}
	body := map[string]any{"albums": out, "gone": gone}
	if session, _ := auth.SessionFromContext(r.Context()); session.Role == "admin" {
		if body["people"], err = a.peopleAlbums(r.Context()); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database albums query failed")
			return
		}
	}
	writeJSON(w, http.StatusOK, body)
}

func (a *App) handleAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	name, search, err := a.album(r.Context(), id)
	if err != nil {
		albumError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": name, "search": search})
}

func (a *App) album(ctx context.Context, id int64) (string, *albumSearch, error) {
	var name string
	var raw sql.NullString
	err := a.db.Reader.QueryRowContext(ctx, `SELECT name,search FROM tgdl_albums WHERE id=?`, id).Scan(&name, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, errNoAlbum
	}
	if err != nil || !raw.Valid {
		return name, nil, err
	}
	search := &albumSearch{}
	return name, search, json.Unmarshal([]byte(raw.String), search)
}

func (a *App) handleAlbumCreate(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	name, ok := albumName(w, body)
	if !ok {
		return
	}
	var saved any
	if raw, there := body["search"]; there && raw != nil {
		var search albumSearch
		encoded, _ := json.Marshal(raw)
		if json.Unmarshal(encoded, &search) != nil || len(encoded) > 2000 {
			writeJSONError(w, http.StatusBadRequest, "`search` must be an object with q, type, groupId, tag or person")
			return
		}
		search.Q, search.Tag = strings.TrimSpace(search.Q), foldTag(search.Tag)
		if search.Person = strings.TrimSpace(search.Person); search.Person != "" && search.Q != search.Person && !strings.HasPrefix(search.Q, search.Person+" ") {
			search.Q = strings.TrimSpace(search.Person + " " + search.Q)
		}
		if search.Type == "all" {
			search.Type = ""
		}
		if search == (albumSearch{}) {
			writeJSONError(w, http.StatusBadRequest, "The search is empty")
			return
		}
		encoded, _ = json.Marshal(search)
		saved = string(encoded)
	}
	ids, ok := albumIDs(w, body, saved != nil || body["ids"] == nil)
	if !ok {
		return
	}
	tx, err := a.db.Writer.BeginTx(r.Context(), nil)
	if err != nil {
		albumError(w, err)
		return
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	result, err := tx.ExecContext(r.Context(), `INSERT INTO tgdl_albums(name,search,created_at) VALUES(?,?,?)`, name, saved, now)
	if err != nil {
		albumError(w, err)
		return
	}
	id, _ := result.LastInsertId()
	var added int64
	if saved == nil && ids != "" {
		if added, err = addToAlbum(r.Context(), tx, id, ids, now); err != nil {
			albumError(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		albumError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": id, "name": name, "added": added})
}

func (a *App) handleAlbumRename(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	name, ok := albumName(w, body)
	if !ok {
		return
	}
	result, err := a.db.Writer.ExecContext(r.Context(), `UPDATE tgdl_albums SET name=? WHERE id=?`, name, id)
	albumDone(w, result, err, map[string]any{"success": true, "id": id, "name": name})
}

// handleAlbumDelete deletes the album only, never its files.
func (a *App) handleAlbumDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	result, err := a.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_albums WHERE id=?`, id)
	albumDone(w, result, err, map[string]any{"success": true})
}

func (a *App) handleAlbumFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	ids, ok := albumIDs(w, body, false)
	if !ok {
		return
	}
	_, search, err := a.album(r.Context(), id)
	if err != nil {
		albumError(w, err)
		return
	}
	if search != nil {
		writeJSONError(w, http.StatusBadRequest, "A saved search picks its files by itself")
		return
	}
	var changed int64
	if remove, _ := body["remove"].(bool); remove {
		result, err := a.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_album_files WHERE album_id=? AND download_id IN (SELECT value FROM json_each(?))`, id, ids)
		if err != nil {
			albumError(w, err)
			return
		}
		changed, _ = result.RowsAffected()
	} else if changed, err = addToAlbum(r.Context(), a.db.Writer, id, ids, time.Now().UnixMilli()); err != nil {
		albumError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "changed": changed})
}

// handleAlbumsContaining says how many of the given files each album has.
func (a *App) handleAlbumsContaining(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	ids, ok := albumIDs(w, body, false)
	if !ok {
		return
	}
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT album_id,COUNT(*) FROM tgdl_album_files WHERE download_id IN (SELECT value FROM json_each(?)) GROUP BY album_id`, ids)
	if err != nil {
		albumError(w, err)
		return
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var id, count int64
		if err := rows.Scan(&id, &count); err != nil {
			albumError(w, err)
			return
		}
		counts[strconv.FormatInt(id, 10)] = count
	}
	if err := rows.Err(); err != nil {
		albumError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
}

type sqlExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func addToAlbum(ctx context.Context, db sqlExecer, album int64, ids string, now int64) (int64, error) {
	result, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_album_files(album_id,download_id,added_at) SELECT ?,id,? FROM downloads WHERE id IN (SELECT value FROM json_each(?))`, album, now, ids)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func albumName(w http.ResponseWriter, body map[string]any) (string, bool) {
	name, _ := body["name"].(string)
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > 100 {
		writeJSONError(w, http.StatusBadRequest, "Body must include a `name` of 1 to 100 characters")
		return "", false
	}
	return name, true
}

// albumIDs returns the body's ids as a JSON array for json_each.
func albumIDs(w http.ResponseWriter, body map[string]any, optional bool) (string, bool) {
	raw, _ := body["ids"].([]any)
	if len(raw) == 0 {
		if optional {
			return "", true
		}
		writeJSONError(w, http.StatusBadRequest, "`ids` must be a non-empty array")
		return "", false
	}
	if len(raw) > 5000 {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "Too many ids in one request (max 5000)", "max": 5000})
		return "", false
	}
	ids := make([]int64, 0, len(raw))
	for _, value := range raw {
		id, err := strconv.ParseInt(toString(value), 10, 64)
		if err != nil || id <= 0 {
			writeJSONError(w, http.StatusBadRequest, "Invalid id")
			return "", false
		}
		ids = append(ids, id)
	}
	encoded, _ := json.Marshal(ids)
	return string(encoded), true
}

func albumDone(w http.ResponseWriter, result sql.Result, err error, out map[string]any) {
	if err == nil {
		if count, _ := result.RowsAffected(); count == 0 {
			err = errNoAlbum
		}
	}
	if err != nil {
		albumError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func albumError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoAlbum):
		writeJSONError(w, http.StatusNotFound, "Album not found")
	case strings.Contains(err.Error(), "UNIQUE constraint failed: tgdl_albums.name"):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "An album with this name exists already", "code": "ALBUM_EXISTS"})
	default:
		writeJSONError(w, http.StatusInternalServerError, "Album update failed")
	}
}

// narrowToAlbum turns a saved search into the query it stands for. What the
// person picks on top narrows it further.
func (a *App) narrowToAlbum(ctx context.Context, q *galleryQuery) error {
	if q.album == 0 {
		return nil
	}
	_, search, err := a.album(ctx, q.album)
	if err != nil {
		return err
	}
	if search == nil {
		q.upTo = 0
		return nil
	}
	q.album = 0
	q.search = strings.TrimSpace(search.words() + " " + q.search)
	q.tags = append(q.tags, search.Tag)
	if search.Person != "" {
		if q.person != "" && !slices.Equal(foldName(q.person), foldName(search.Person)) {
			q.none = true
		}
		q.person = search.Person
	}
	if search.GroupID != "" {
		if q.groupID != "" && q.groupID != search.GroupID {
			q.none = true
		}
		q.groupID = search.GroupID
	}
	if search.Type != "" {
		if q.typeName != "" && q.typeName != "all" && q.typeName != search.Type {
			q.none = true
		}
		q.typeName = search.Type
	}
	return nil
}

// renamedInAlbums keeps saved searches about somebody who got another name.
func (a *App) renamedInAlbums(ctx context.Context, before, after string) error {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id,search FROM tgdl_albums WHERE json_extract(search,'$.person') IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	changed := map[int64]albumSearch{}
	for rows.Next() {
		var id int64
		var raw string
		var search albumSearch
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		if json.Unmarshal([]byte(raw), &search) != nil || !slices.Equal(foldName(search.Person), foldName(before)) {
			continue
		}
		search.Q, search.Person = strings.TrimSpace(after+" "+search.words()), after
		changed[id] = search
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for id, search := range changed {
		raw, _ := json.Marshal(search)
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_albums SET search=? WHERE id=?`, string(raw), id); err != nil {
			return err
		}
	}
	return nil
}

// ─── Hashtags ───────────────────────────────────────────────────────

// Not after a letter, a slash or an ampersand: links have # of their own.
var hashtagText = regexp.MustCompile(`(?:^|[^\p{L}\p{M}\p{N}_/&#=?])#([\p{L}\p{M}\p{N}_]+)`)

func foldTag(tag string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
}

// hashtags lists the tags of a caption, each once, as they are written.
func hashtags(caption string) []string {
	if !strings.Contains(caption, "#") {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range hashtagText.FindAllStringSubmatch(caption, -1) {
		if folded := foldTag(m[1]); !seen[folded] && strings.ContainsFunc(m[1], unicode.IsLetter) {
			seen[folded] = true
			out = append(out, m[1])
		}
	}
	return out
}

// taggedFiles is the ids of the files with a tag, as a JSON array: #cat does
// not find #category.
func taggedFiles(ctx context.Context, tx *sql.Tx, tag string) (string, error) {
	query, arg := `SELECT id,caption FROM downloads WHERE caption LIKE ? ESCAPE '\'`, "%#"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(tag)+"%"
	if utf8.RuneCountInString(tag) >= 2 {
		query, arg = `SELECT id,caption FROM downloads WHERE id IN (SELECT rowid FROM tgdl_captions_fts WHERE tgdl_captions_fts MATCH ?)`, `"#`+strings.ReplaceAll(tag, `"`, `""`)+`"`
	}
	rows, err := tx.QueryContext(ctx, query, arg)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		var caption string
		if err := rows.Scan(&id, &caption); err != nil {
			return "", err
		}
		for _, found := range hashtags(caption) {
			if foldTag(found) == tag {
				ids = append(ids, id)
				break
			}
		}
	}
	encoded, _ := json.Marshal(ids)
	return string(encoded), rows.Err()
}

func (a *App) handleHashtags(w http.ResponseWriter, r *http.Request) {
	_, limit := galleryPageLimit(r.URL.Query(), 500, false)
	rows, err := a.db.Reader.QueryContext(r.Context(), `SELECT caption,COUNT(*) FROM downloads WHERE caption LIKE '%#%' GROUP BY caption`)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database hashtags query failed")
		return
	}
	defer rows.Close()
	type tagCount struct {
		Tag   string `json:"tag"`
		Count int64  `json:"count"`
		most  int64
	}
	found := map[string]*tagCount{}
	for rows.Next() {
		var caption string
		var count int64
		if err := rows.Scan(&caption, &count); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database hashtags query failed")
			return
		}
		for _, tag := range hashtags(caption) {
			folded := foldTag(tag)
			t := found[folded]
			if t == nil {
				t = &tagCount{}
				found[folded] = t
			}
			t.Count += count
			if count > t.most {
				t.Tag, t.most = tag, count
			}
		}
	}
	if err := rows.Err(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database hashtags query failed")
		return
	}
	out := make([]*tagCount, 0, len(found))
	for _, t := range found {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return foldTag(out[i].Tag) < foldTag(out[j].Tag)
	})
	writeJSON(w, http.StatusOK, map[string]any{"total": len(out), "tags": out[:min(limit, len(out))]})
}
