package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/sight"
)

func (a *App) handleAPIDownloadsAll(w http.ResponseWriter, r *http.Request) {
	page, limit := galleryPageLimit(r.URL.Query(), 500, false)
	files, total, err := a.queryGalleryFiles(r, galleryQuery{typeName: r.URL.Query().Get("type"), pinnedOnly: truthy(r.URL.Query().Get("pinned")), pinnedFirst: truthy(r.URL.Query().Get("pinnedFirst")), sort: r.URL.Query().Get("sort"), limit: limit, offset: (page - 1) * limit})
	if errors.Is(err, errNoAlbum) {
		albumError(w, err)
		return
	}
	if errors.Is(err, errNotLookedAt) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "NOT_LOOKED_AT"})
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database downloads query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "total": total, "page": page, "totalPages": pages(total, limit)})
}

func (a *App) handleAPIDownloadsGroup(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	if groupID == "" || groupID == "all" || groupID == "search" {
		http.NotFound(w, r)
		return
	}
	page, limit := galleryPageLimit(r.URL.Query(), 500, true)
	files, total, err := a.queryGalleryFiles(r, galleryQuery{perGroup: true, groupID: groupID, typeName: r.URL.Query().Get("type"), pinnedOnly: truthy(r.URL.Query().Get("pinned")), pinnedFirst: truthy(r.URL.Query().Get("pinnedFirst")), sort: r.URL.Query().Get("sort"), limit: limit, offset: max(0, (page-1)*limit)})
	if errors.Is(err, errNoAlbum) {
		albumError(w, err)
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database downloads query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "total": total, "page": page, "totalPages": pages(total, limit)})
}

func (a *App) handleAPIDownloadsSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page, limit := galleryPageLimit(r.URL.Query(), 200, false)
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"files": []any{}, "total": 0, "page": page, "totalPages": 0})
		return
	}
	files, total, err := a.queryGalleryFiles(r, galleryQuery{newest: r.URL.Query().Get("order") == "newest", search: q, shown: true, groupID: r.URL.Query().Get("groupId"), typeName: r.URL.Query().Get("type"), pinnedOnly: truthy(r.URL.Query().Get("pinned")), pinnedFirst: truthy(r.URL.Query().Get("pinnedFirst")), sort: r.URL.Query().Get("sort"), limit: limit, offset: (page - 1) * limit})
	if errors.Is(err, errNoAlbum) {
		albumError(w, err)
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database search query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "total": total, "page": page, "totalPages": pages(total, limit), "q": q})
}

type galleryQuery struct {
	groupID, search, typeName, sort           string
	pinnedOnly, pinnedFirst, newest, perGroup bool
	watching                                  bool
	gone                                      bool          // posts deleted on Telegram
	today                                     bool          // arrived in the last 24 hours
	file                                      int64         // only this one
	album                                     int64         // files of this album
	addedBy                                   int64         // put into it by hand until then (ms)
	upTo                                      int64         // found by its search among files up to this id
	bytes                                     *int64        // set to the size of all that matches
	tags                                      []string      // files with all of these hashtags
	none                                      bool          // asks for two things that exclude each other
	from, to                                  int64         // posted from, and before (seconds)
	memories                                  bool          // photos and videos fit to come up by themselves
	unsafe                                    float64       // with memories: this NSFW score or higher stays away
	without                                   []string      // with memories: not from these chats
	months                                    *[]monthCount // count per month of the post instead of reading files
	ahead                                     int           // seconds the reader's clock is ahead of UTC, for months
	like                                      int64         // looks like this file
	person                                    string        // shows somebody of this name
	shown                                     bool          // search also finds by what pictures show
	limit, offset                             int
}

func galleryPageLimit(values url.Values, cap int, allowNegative bool) (int, int) {
	page, err := strconv.Atoi(values.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	limit, err := strconv.Atoi(values.Get("limit"))
	if err != nil || limit == 0 {
		limit = 50
	}
	if allowNegative && limit < 0 {
		return page, -1
	}
	if limit < 1 {
		limit = 50
	}
	if limit > cap {
		limit = cap
	}
	return page, limit
}
func truthy(value string) bool { return value == "1" || strings.EqualFold(value, "true") }

// queryGalleryFiles performs counts and page reads in one SQLite snapshot.
// Query failures of the search index are returned, not hidden. A search that
// finds nothing by words looks for the text as typed inside names.
func (a *App) queryGalleryFiles(r *http.Request, q galleryQuery) ([]map[string]any, int64, error) {
	if q.album == 0 {
		q.album, _ = strconv.ParseInt(r.URL.Query().Get("album"), 10, 64)
	}
	if q.like == 0 {
		q.like, _ = strconv.ParseInt(r.URL.Query().Get("like"), 10, 64)
	}
	if q.file == 0 {
		q.file, _ = strconv.ParseInt(r.URL.Query().Get("file"), 10, 64)
	}
	if q.from == 0 && q.to == 0 {
		q.from, _ = strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		q.to, _ = strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	}
	if q.sort == "" && (q.from != 0 || q.to != 0) {
		q.sort = "posted"
	}
	q.gone = q.gone || truthy(r.URL.Query().Get("gone"))
	q.tags = append(q.tags, r.URL.Query().Get("tag"))
	if q.person == "" {
		q.person = strings.TrimSpace(r.URL.Query().Get("person"))
	}
	session, signedIn := auth.SessionFromContext(r.Context())
	// Names of people are for the admin, and for what the admin set up: the
	// bot, and albums that are saved searches.
	names := !signedIn || session.Role == "admin" || q.search == ""
	if q.person != "" && signedIn && session.Role != "admin" {
		return nil, 0, errNoAlbum
	}
	if personOf(r.Context()) != nil && (q.album != 0 || q.like != 0 && !a.mayRead(r.Context(), q.like)) {
		return nil, 0, errNoAlbum // albums are not theirs to see, nor is that file
	}
	if err := a.narrowToAlbum(r.Context(), &q); err != nil {
		return nil, 0, err
	}
	config, err := a.config.Load(r.Context())
	if err != nil {
		return nil, 0, err
	}
	groups := configuredGroups(config)
	include := r.URL.Query().Get("include")
	peers := session.Role == "admin" && !q.watching && (include == "peers" || include == "all")
	// Before the snapshot: a picture nobody looked at yet is looked at now.
	var vectors [][]float32
	var people []namedPerson // for the words of the search
	var them []int64         // who is asked for by name
	if q.search != "" && names || q.person != "" {
		if people, err = namedPeople(r.Context(), a.db.Reader); err != nil {
			return nil, 0, err
		}
		them = peopleCalled(people, q.person)
		if !names {
			people = nil
		}
	}
	about, who := q.search, [][]int64(nil)
	if q.like != 0 {
		if vectors, err = a.pictureSearch.shownBy(r.Context(), q.like); err != nil {
			return nil, 0, err
		}
	} else if q.shown && q.search != "" {
		// "Anna on a bike": pictures of a bike, among those of Anna.
		who, about = peopleIn(people, q.search)
		if about != "" {
			if v := a.pictureSearch.about(about); v != nil {
				vectors = [][]float32{v}
			}
		}
	}
	tx, err := a.db.Reader.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	where, args := galleryNarrowing(q)
	theirs, theirsArgs := onlyTheirs(r.Context(), "d.group_id")
	where, args = where+theirs, append(args, theirsArgs...)
	collected := q.like != 0 || q.album != 0 || q.none || q.gone || q.file != 0 || q.person != ""
	if q.person != "" {
		shows, showsArgs := showing("d.id", them)
		where, args = where+" AND "+shows, append(args, showsArgs...)
	}
	for _, tag := range q.tags {
		if tag = foldTag(tag); tag == "" {
			continue
		}
		ids, err := taggedFiles(r.Context(), tx, tag)
		if err != nil {
			return nil, 0, err
		}
		where += " AND d.id IN (SELECT value FROM json_each(?))"
		args = append(args, ids)
		collected = true
	}
	all, allArgs := where, slices.Clone(args) // before the search
	for _, ids := range who {
		shows, showsArgs := showing("d.id", ids)
		all, allArgs = all+" AND "+shows, append(allArgs, showsArgs...)
	}
	// Albums and tags are about this library's own files.
	peers = peers && !collected
	from := " FROM downloads d LEFT JOIN seekbar_sprites sb ON sb.download_id = d.id"
	order := "d.created_at DESC, d.id DESC"
	localColumns := `d.id, CAST(d.group_id AS TEXT) AS group_id, d.group_name, d.file_name,
        d.file_path, d.file_size, d.file_type, CAST(d.created_at AS TEXT) AS created_at,
        d.pending_until, d.rescued_at, d.pinned, sb.duration_sec, 'self' AS peer_id,
        NULL AS peer_name, d.message_id, NULLIF(d.posted_at,0) AS posted_at, d.caption, d.reactions, d.views, `
	var total int64
	var orderArgs []any
	localWhere, localArgs := where, args
	if q.search != "" {
		match, matchArgs := librarySearchWhere(q.search, people)
		if match != "" {
			localWhere, localArgs = where+match, append(append([]any(nil), args...), matchArgs...)
			if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*)"+from+" WHERE "+localWhere, localArgs...).Scan(&total); err != nil {
				return nil, 0, err
			}
		}
		// Peers share names, not captions.
		pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q.search) + "%"
		where += ` AND (d.file_name LIKE ? ESCAPE '\' OR d.group_name LIKE ? ESCAPE '\')`
		args = append(args, pattern, pattern)
		if total == 0 {
			// Part of a name, as typed: "026-05" in 2026-05-01.jpg.
			localWhere, localArgs = where, args
		} else if !q.newest && q.sort == "" {
			// Best match first: names before captions.
			order = "(d.file_name LIKE ? ESCAPE '\\' OR d.group_name LIKE ? ESCAPE '\\') DESC, " + order
			orderArgs = []any{pattern, pattern}
		}
	}
	var seen []sighting
	shown := "NULL AS shown"
	if len(vectors) > 0 {
		if seen, err = a.sightings(r.Context(), tx, vectors, q.like == 0, all, allArgs); err != nil {
			return nil, 0, err
		}
		if len(who) == 0 {
			seen = slices.DeleteFunc(seen, func(s sighting) bool { return q.like == 0 && s.score < sight.WordsLeast })
		}
		join := " LEFT JOIN"
		if q.like != 0 {
			seen = slices.DeleteFunc(seen, func(s sighting) bool { return s.id == q.like })
			join = " JOIN"
		} else {
			var late []int64
			if total > 0 {
				var none []int64
				if none, late, err = lesserWords(r.Context(), tx, q.search, people, localWhere, localArgs); err != nil {
					return nil, 0, err
				}
				if len(none)+len(late) > 0 {
					raw, _ := json.Marshal(slices.Concat(none, late))
					localWhere, localArgs = "("+localWhere+") AND d.id NOT IN (SELECT value FROM json_each(?))", append(slices.Clone(localArgs), string(raw))
				}
			}
			if seen, err = withoutWords(r.Context(), tx, seen, localWhere, localArgs); err != nil {
				return nil, 0, err
			}
			seen = afterPictures(seen, late)
			localWhere = "(shown.id IS NOT NULL OR " + localWhere + ")"
		}
		shown = "shown.rank AS shown"
		from += join + " (SELECT value AS id, key AS rank FROM json_each(?)) shown ON shown.id = d.id"
		localArgs = append([]any{sightingIDs(seen)}, localArgs...)
	}
	localColumns += shown
	switch q.sort {
	case "posted":
		order = postedOrder + " DESC, d.message_id DESC, d.id DESC"
	case "posted_asc":
		order = postedOrder + ", d.message_id, d.id"
	case "size":
		order = "d.file_size DESC, d.id DESC"
	case "liked":
		order = "d.reactions DESC, d.views DESC, d.id DESC"
	}
	if peers {
		// The legacy merged feed omits rescue metadata on both catalog sides.
		localColumns = strings.Replace(localColumns, "d.pending_until, d.rescued_at", "NULL AS pending_until, NULL AS rescued_at", 1)
		localColumns += ", CAST(strftime('%s', d.created_at) AS INTEGER) * 1000 AS sort_ts, " + postedOrder + " * 1000 AS posted_ts"
		peerColumns := `d.remote_id AS id, d.group_id, d.group_name, d.file_name, d.file_path,
            d.file_size, d.file_type, d.created_at, NULL AS pending_until, NULL AS rescued_at,
            0 AS pinned, NULL AS duration_sec, d.peer_id, p.name AS peer_name, NULL AS message_id,
            NULL AS posted_at, NULL AS caption, NULL AS reactions, NULL AS views, NULL AS shown, CAST(d.created_at AS INTEGER) AS sort_ts, CAST(d.created_at AS INTEGER) AS posted_ts`
		peerWhere := strings.ReplaceAll(where, "d.pinned = 1", "0 = 1")
		// Peers share when a file came, not when it was posted.
		peerWhere = strings.ReplaceAll(peerWhere, postedOrder, "CAST(d.created_at AS INTEGER) / 1000")
		peerArgs := append([]any(nil), args...)
		// Per-group routes honor peerId. All-media retains the released
		// include=peers behavior; a separate API change can narrow that later.
		if q.perGroup && r.URL.Query().Get("peerId") != "" {
			localWhere += " AND 0 = 1"
			peerWhere += " AND d.peer_id = ?"
			peerArgs = append(peerArgs, r.URL.Query().Get("peerId"))
		}
		from = " FROM (SELECT " + localColumns + from + " WHERE " + localWhere +
			" UNION ALL SELECT " + peerColumns + " FROM peer_downloads d LEFT JOIN peers p ON p.peer_id = d.peer_id WHERE " + peerWhere + ") d"
		localWhere, localArgs = "1 = 1", append(append([]any(nil), localArgs...), peerArgs...)
		localColumns = "d.id, d.group_id, d.group_name, d.file_name, d.file_path, d.file_size, d.file_type, d.created_at, d.pending_until, d.rescued_at, d.pinned, d.duration_sec, d.peer_id, d.peer_name, d.message_id, d.posted_at, d.caption, d.reactions, d.views, d.shown"
		orderArgs = nil
		switch q.sort {
		case "posted":
			order = "d.posted_ts DESC, d.message_id DESC, d.id DESC"
		case "posted_asc":
			order = "d.posted_ts, d.message_id, d.id"
		case "size", "liked":
		default:
			order = "d.sort_ts DESC, d.id DESC"
		}
	}
	if q.watching {
		order = watchingOrder
	}
	if q.gone && q.sort == "" && q.search == "" {
		order = "d.gone_at DESC, d.id DESC"
	}
	if q.pinnedFirst {
		order = "d.pinned DESC, " + order
	}
	from += " WHERE " + localWhere
	if len(vectors) > 0 {
		// What the words found, then what looks like it, the closest first.
		rank := "shown.rank"
		if peers {
			rank = "d.shown"
		}
		order = rank + " IS NOT NULL, " + rank + ", " + order
		total = 0
	}
	if q.months != nil {
		posted := postedOrder
		if peers {
			posted = "d.posted_ts / 1000"
		}
		*q.months, err = countMonths(r.Context(), tx, posted, from, localArgs, q.ahead)
		return nil, 0, err
	}
	if q.search == "" || total == 0 || peers {
		if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*)"+from, localArgs...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	if q.bytes != nil {
		if err := tx.QueryRowContext(r.Context(), "SELECT COALESCE(SUM(d.file_size),0)"+from, localArgs...).Scan(q.bytes); err != nil {
			return nil, 0, err
		}
	}
	query := "SELECT " + localColumns + from + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	rows, err := tx.QueryContext(r.Context(), query, append(append(append([]any(nil), localArgs...), orderArgs...), q.limit, q.offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	archiveOnline := map[string]archiveLocationView{}
	var mediaRoot *os.Root
	rootChecked := false
	defer func() {
		if mediaRoot != nil {
			_ = mediaRoot.Close()
		}
	}()
	for rows.Next() {
		var id, pinned int64
		var groupID, groupName, name, filePath, kind, peerID, peerName, caption sql.NullString
		var size, pending, rescued, messageID, posted, reactions, views, rank sql.NullInt64
		var duration sql.NullFloat64
		var created any
		if err := rows.Scan(&id, &groupID, &groupName, &name, &filePath, &size, &kind, &created, &pending, &rescued, &pinned, &duration, &peerID, &peerName, &messageID, &posted, &caption, &reactions, &views, &rank); err != nil {
			return nil, 0, err
		}
		displayName := groupName.String
		if configured := toString(groups[groupID.String]["name"]); configured != "" {
			displayName = configured
		}
		fileName, folder := name.String, galleryFolder(kind.String)
		stored := strings.ReplaceAll(filePath.String, "\\", "/")
		fullPath := stored
		if !strings.Contains(fullPath, "/") {
			// Filename-only legacy rows use the group layout. If that file is
			// absent, an existing root file is authoritative (e.g. after reindex).
			// Check both within downloads/ so a root basename cannot shadow an
			// established legacy file or escape via a symlink.
			fullPath = galleryGroupFolder(displayName) + "/" + folder + "/" + fileName
			if stored != "" && peerID.String == "self" {
				if !rootChecked {
					mediaRoot, _ = os.OpenRoot(a.downloadsDir)
					rootChecked = true
				}
				if mediaRoot != nil {
					legacy, legacyErr := mediaRoot.Stat(fullPath)
					if errors.Is(legacyErr, os.ErrNotExist) || (legacyErr == nil && !legacy.Mode().IsRegular()) {
						info, err := mediaRoot.Stat(stored)
						if err == nil && info.Mode().IsRegular() {
							fullPath = stored
						}
					}
				}
			}
		}
		item := map[string]any{
			"id": id, "name": nullableString(name), "path": nullableString(filePath), "fullPath": fullPath,
			"size": nullableInt(size), "sizeFormatted": formatBytes(nullableInt64(size)), "type": folder,
			"extension": filepath.Ext(fileName), "modified": created, "pendingUntil": nullableInt(pending),
			"rescuedAt": nullableInt(rescued), "pinned": pinned == 1, "peer_id": peerID.String,
			"peer_name": nullableString(peerName), "duration": nullableFloat(duration),
		}
		if posted.Valid {
			item["postedAt"] = posted.Int64 * 1000
		}
		if rank.Valid && int(rank.Int64) < len(seen) {
			item["shown"] = true
			if at := seen[rank.Int64].at; at > 0 {
				item["shownAt"] = at
			}
		}
		if reactions.Int64 > 0 {
			item["reactions"] = reactions.Int64
		}
		if views.Int64 > 0 {
			item["views"] = views.Int64
		}
		if caption.String != "" {
			item["caption"] = caption.String
		}
		if peerID.String == "self" && kind.String != "stories" {
			if messageID.Valid && messageID.Int64 > 0 {
				// Lets the viewer open the archived message this file came from.
				item["messageId"] = messageID.Int64
				item["messageLink"] = "linked"
				if link := telegramMessageLink(groupID.String, toString(groups[groupID.String]["username"]), messageID.Int64, 0); link != "" {
					item["telegramLink"] = link // #147
				}
			} else {
				// Reindexed files whose name has no message number get a
				// placeholder id; Recovery → Relink finds the real one.
				item["messageLink"] = "unlinked"
			}
		}
		if !filePath.Valid && peerID.String == "self" {
			a.describeArchived(tx, r.Context(), id, item, archiveOnline)
		}
		if !q.perGroup {
			item["groupId"] = nullableString(groupID)
			if displayName != "" {
				item["groupName"] = displayName
			} else {
				item["groupName"] = nil
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := describeGone(r.Context(), tx, out); err != nil {
		return nil, 0, err
	}
	if session.Role == "admin" {
		if err := describeWatched(r.Context(), tx, out); err != nil {
			return nil, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func galleryNarrowing(q galleryQuery) (string, []any) {
	where, args := "1 = 1", []any{}
	if q.groupID != "" {
		where += " AND d.group_id = ?"
		args = append(args, q.groupID)
	}
	kinds := map[string]string{"images": "photo", "videos": "video", "audio": "audio", "documents": "document"}
	if kind := kinds[q.typeName]; kind != "" {
		where += " AND d.file_type = ?"
		args = append(args, kind)
	}
	if q.pinnedOnly {
		where += " AND d.pinned = 1"
	}
	if q.watching {
		where += watchingWhere()
	}
	if q.album != 0 {
		where += " AND d.id IN (SELECT download_id FROM tgdl_album_files WHERE album_id = ? AND (? = 0 OR added_at <= ?))"
		args = append(args, q.album, q.addedBy, q.addedBy)
	}
	if q.upTo != 0 {
		where += " AND d.id <= ?"
		args = append(args, q.upTo)
	}
	if q.gone {
		where += " AND d.gone_at IS NOT NULL"
	}
	if q.today {
		where += " AND d.created_at >= datetime('now','-1 day')"
	}
	if q.file != 0 {
		where += " AND d.id = ?"
		args = append(args, q.file)
	}
	if q.none {
		where += " AND 0 = 1"
	}
	if q.from != 0 {
		where += " AND " + postedOrder + " >= ?"
		args = append(args, q.from)
	}
	if q.to != 0 {
		where += " AND " + postedOrder + " < ?"
		args = append(args, q.to)
	}
	if q.memories {
		where += " AND d.file_type IN ('photo','video') AND COALESCE(d.nsfw_score,0) < ? AND COALESCE(d.nsfw_whitelist,0) = 0"
		args = append(args, q.unsafe)
		if len(q.without) > 0 {
			raw, _ := json.Marshal(q.without)
			where += " AND CAST(d.group_id AS TEXT) NOT IN (SELECT value FROM json_each(?))"
			args = append(args, string(raw))
		}
	}
	return where, args
}

func galleryGroupFolder(name string) string {
	if name == "" {
		return "unknown"
	}
	return strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
}

func galleryFolder(fileType string) string {
	switch fileType {
	case "photo":
		return "images"
	case "video":
		return "videos"
	case "audio":
		return "audio"
	case "sticker":
		return "stickers"
	default:
		return "documents"
	}
}
