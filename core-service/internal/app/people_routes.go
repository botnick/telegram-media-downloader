package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// What somebody may ask for who sees chosen chats only. They do not get the
// routes of everybody else with checks on top: they have a list of their own,
// and what is not on it does not exist for them. A route belongs here only
// when everything it answers with is about their chats.

func (a *App) newPersonRoutes(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	plain := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, h) }
	// {id} is a file.
	file := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || !a.mayRead(r.Context(), id) {
				notTheirs(w)
				return
			}
			h(w, r)
		})
	}
	// {id} is a chat.
	chat := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !personOf(r.Context()).Sees(strings.TrimSuffix(r.PathValue("id"), ".jpg")) {
				notTheirs(w)
				return
			}
			h(w, r)
		})
	}

	// These read the person themselves (onlyTheirs).
	plain("GET /api/downloads", a.handleAPIDownloads)
	plain("GET /api/downloads/all", a.handleAPIDownloadsAll)
	plain("GET /api/downloads/search", a.handleAPIDownloadsSearch)
	plain("GET /api/timeline", a.handleTimeline)
	plain("GET /api/year", a.handleYear)
	plain("GET /api/on-this-day", a.handleOnThisDay)
	plain("GET /api/music", a.handleMusic)
	plain("GET /api/groups", a.handlePersonGroups)
	plain("GET /api/stats", a.handlePersonStats)

	chat("GET /api/downloads/{id}", a.handleAPIDownloadsGroup)
	chat("GET /api/groups/{id}/stats", a.handleAPIGroupStats)
	chat("GET /api/groups/{id}/files", a.handleAPIGroupFiles)
	chat("GET /api/groups/{id}/photo", a.handleGroupPhoto)
	chat("GET /photos/{id}", a.handlePhoto)

	file("GET /api/downloads/{id}/transcript", a.speech.handleTranscript)
	file("GET /api/downloads/{id}/picture-text", a.pictureText.handleText)
	file("GET /api/thumbs/{id}", a.handleThumb)
	file("GET /api/seekbar/meta/{id}", a.handleSeekbarMeta)
	file("GET /api/seekbar/sprite/{id}", a.handleSeekbarSprite)
	file("GET /api/playable/{id}", a.handlePlayable)
	file("GET /api/playable/{id}/file", a.handlePlayableFile)
	file("GET /api/music/{id}/lyrics", a.handleLyrics)

	plain("GET /files/{path...}", a.handlePersonFile)

	for _, area := range []string{"/api/", "/v1/", "/files/", "/photos/", "/ws"} {
		plain(area, func(w http.ResponseWriter, _ *http.Request) { adminOnly(w) })
	}
	mux.Handle("/", static)
	return mux
}

// The same answer for what is not there and what is not theirs.
func notTheirs(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSONError(w, http.StatusNotFound, "Not found")
}

// personOf is nil for the admin and guests, who see every chat.
func personOf(ctx context.Context) *auth.Person {
	session, _ := auth.SessionFromContext(ctx)
	return session.Person
}

// onlyTheirs narrows a query to the chats of the person who asks.
func onlyTheirs(ctx context.Context, column string) (string, []any) {
	p := personOf(ctx)
	if p == nil {
		return "", nil
	}
	chats, _ := json.Marshal(append([]string{}, p.Chats...))
	return " AND " + column + " IN (SELECT value FROM json_each(?))", []any{string(chats)}
}

// mayRead reports whether a file is one the person who asks may see.
func (a *App) mayRead(ctx context.Context, id int64) bool {
	if personOf(ctx) == nil {
		return true
	}
	theirs, args := onlyTheirs(ctx, "group_id")
	var one int
	return a.db.Reader.QueryRowContext(ctx, `SELECT 1 FROM downloads WHERE id=?`+theirs, append([]any{id}, args...)...).Scan(&one) == nil
}

// handlePersonFile finds out whose file a path is before it is opened.
func (a *App) handlePersonFile(w http.ResponseWriter, r *http.Request) {
	p := personOf(r.Context())
	rel, ok := normalizeDecodedFilePath(r.PathValue("path"))
	if !ok || rel == "" || strings.HasPrefix(rel, "_clusterref/") || r.URL.Query().Has("peer") {
		notTheirs(w)
		return
	}
	if theirs, err := a.pathOf(r.Context(), p, rel); err != nil || !theirs {
		if err != nil && r.Context().Err() == nil {
			a.logf("File access: %v", err)
		}
		notTheirs(w)
		return
	}
	if !p.Download && r.URL.Query().Get("inline") != "1" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Downloading is not part of this access", "code": "NO_DOWNLOAD"})
		return
	}
	a.handleFile(w, r)
}

// pathOf reports whether the file at a path under downloads/ belongs to one of
// the person's chats. handleFile looks there first and in the archive
// locations next, so this does too.
func (a *App) pathOf(ctx context.Context, p *auth.Person, rel string) (bool, error) {
	back := strings.ReplaceAll(rel, "/", `\`)
	known, theirs, err := a.chatsAt(ctx, p, `file_path IN (?,?,?,?)`, rel, back, "data/downloads/"+rel, `data\downloads\`+back)
	if err != nil || known {
		return theirs, err
	}
	known, theirs, err = a.chatsAt(ctx, p, `archive_location IS NOT NULL AND archive_path=?`, rel)
	if err != nil || known {
		return theirs, err
	}
	// Old entries have the bare name; the page asks for the folder it would
	// be in (queryGalleryFiles).
	config, err := a.config.Load(ctx)
	if err != nil {
		return false, err
	}
	groups := configuredGroups(config)
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT group_id,COALESCE(group_name,''),COALESCE(file_name,''),COALESCE(file_type,'') FROM downloads WHERE file_path=?`, path.Base(rel))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var chat, name, file, kind string
		if err := rows.Scan(&chat, &name, &file, &kind); err != nil {
			return false, err
		}
		if configured := toString(groups[chat]["name"]); configured != "" {
			name = configured
		}
		if galleryGroupFolder(name)+"/"+galleryFolder(kind)+"/"+file != rel {
			continue
		}
		if !p.Sees(chat) {
			return false, nil // two chats of one name: not certain whose it is
		}
		found = true
	}
	return found, rows.Err()
}

// chatsAt: is there an entry like this, and is one of them in their chats?
func (a *App) chatsAt(ctx context.Context, p *auth.Person, where string, args ...any) (known, theirs bool, err error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT DISTINCT group_id FROM downloads WHERE `+where, args...)
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var chat string
		if err := rows.Scan(&chat); err != nil {
			return false, false, err
		}
		known, theirs = true, theirs || p.Sees(chat)
	}
	return known, theirs, rows.Err()
}

// handlePersonGroups lists their chats, without any of the settings.
func (a *App) handlePersonGroups(w http.ResponseWriter, r *http.Request) {
	rows, err := a.groupAggregates(r)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database group query failed")
		return
	}
	config, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	names := map[string]string{}
	for _, row := range rows {
		names[row.id] = row.name
	}
	groups := configuredGroups(config)
	out := []map[string]any{}
	for _, id := range personOf(r.Context()).Chats {
		group := groups[id]
		name := stringOr(group["name"], names[id])
		if name == "" {
			continue // gone from the library
		}
		item := map[string]any{"id": id, "name": name, "type": group["type"], "enabled": true, "peerId": nil, "peerName": nil, "photoUrl": nil}
		if st, err := os.Stat(filepath.Join(a.dataDir, "photos", id+".jpg")); err == nil && !st.IsDir() {
			item["photoUrl"] = "/photos/" + id + ".jpg"
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePersonStats has the fields of /api/stats, about their chats.
func (a *App) handlePersonStats(w http.ResponseWriter, r *http.Request) {
	theirs, args := onlyTheirs(r.Context(), "group_id")
	var files, size int64
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*),COALESCE(SUM(file_size),0) FROM downloads WHERE 1=1`+theirs, args...).Scan(&files, &size); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database stats query failed")
		return
	}
	chats := len(personOf(r.Context()).Chats)
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": 0, "apiConfigured": true, "diskUsage": size, "diskUsageFormatted": formatBytes(size), "enabledGroups": chats, "maxDiskSize": "0",
		"peerStats": []any{}, "telegramConnected": false, "totalFiles": files, "totalGroups": chats, "totalSize": size,
	})
}

// personLogin signs somebody in with their code. false: it is no such code,
// and the password may still be one of the others.
func (a *App) personLogin(w http.ResponseWriter, r *http.Request, typed string) bool {
	p, err := a.sessions.PersonByCode(r.Context(), typed)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return true
	}
	if p == nil {
		return false
	}
	config, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return true
	}
	web, _ := config["web"].(map[string]any)
	if !auth.IsConfigured(config) || !webBoolValue(web, "enabled", true) {
		return false
	}
	if a.startPersonSession(w, r, p.ID) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "role": "guest"})
	}
	return true
}
