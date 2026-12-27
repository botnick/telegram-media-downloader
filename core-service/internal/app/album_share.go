package app

import (
	"archive/zip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/front"
)

// A link that opens a whole album: a page with its pictures, videos and music
// for someone without an account. Everything below /share/album/{token} checks
// the link again, and that the file asked for is one the link shows.

const sharedPage = 60 // files the page asks for at a time

type albumShare struct {
	id, album, created, expires, lastID int64
	live                                bool
	name, password                      string
}

func registerAlbumShareRoutes(mux *http.ServeMux, a *App) {
	content := newRateLimiter(1800, time.Minute) // each picture is a request
	content.message = "Too many requests — slow down."
	guesses, allGuesses := newRateLimiter(10, 15*time.Minute), newRateLimiter(200, 15*time.Minute)
	guesses.message, allGuesses.message = "Too many wrong passwords. Try again later.", "Too many wrong passwords. Try again later."
	zips := make(chan struct{}, 4)
	page := func(pattern string, serve func(http.ResponseWriter, *http.Request, *albumShare)) {
		mux.Handle(pattern, content.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			if share := a.openAlbumShare(w, r, true); share != nil {
				serve(w, r, share)
			}
		})))
	}
	mux.Handle("GET /share/album/{token}", content.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The page itself says what is wrong with a link, in the visitor's language.
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex")
		inner := r.Clone(r.Context())
		inner.URL.Path, inner.URL.RawPath, inner.URL.RawQuery = "/shared-album.html", "", ""
		mux.ServeHTTP(w, inner)
	})))
	page("GET /share/album/{token}/files", a.handleSharedFiles)
	page("GET /share/album/{token}/thumb/{file}", a.handleSharedThumb)
	page("GET /share/album/{token}/file/{file}", a.handleSharedFile)
	page("GET /share/album/{token}/playable/{file}", a.handleSharedPlayable)
	page("GET /share/album/{token}/playable/{file}/file", a.handleSharedPlayableFile)
	page("GET /share/album/{token}/zip", func(w http.ResponseWriter, r *http.Request, share *albumShare) {
		select {
		case zips <- struct{}{}:
			defer func() { <-zips }()
			a.handleSharedZip(w, r, share)
		case <-r.Context().Done():
		}
	})
	mux.Handle("POST /share/album/{token}/unlock", guesses.wrongOnly(allGuesses.failedLoginMiddleware(http.HandlerFunc(a.handleShareUnlock))))
}

// wrongOnly limits each client's answers of 401, so that opening several
// links with the right password is not counted.
func (l *rateLimiter) wrongOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		l.middleware(next).ServeHTTP(status, r)
		if status.status != http.StatusUnauthorized && status.status != http.StatusTooManyRequests {
			l.refund(clientKey(r))
		}
	})
}

func shareMAC(key []byte, format string, args ...any) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, format, args...)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func albumShareToken(key []byte, id, expires int64) string {
	return strconv.FormatInt(id, 10) + "-" + shareMAC(key, "album|%d|%d", id, expires)
}

// sharePassword is the hash of the password asked for, nil without one.
func sharePassword(w http.ResponseWriter, body map[string]any) (any, bool) {
	password, _ := body["password"].(string)
	if password == "" {
		return nil, true
	}
	if n := utf8.RuneCountInString(password); n < 4 || n > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "The password needs 4 to 200 characters", "code": "SHORT_PASSWORD"})
		return nil, false
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share creation failed")
		return nil, false
	}
	encoded, _ := json.Marshal(hash)
	return string(encoded), true
}

// openAlbumShare is the link of a request, or nil after answering why not.
func (a *App) openAlbumShare(w http.ResponseWriter, r *http.Request, unlocked bool) *albumShare {
	refuse := func(code string) *albumShare {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Share link is not valid", "code": code})
		return nil
	}
	number, _, _ := strings.Cut(r.PathValue("token"), "-")
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id <= 0 {
		return refuse("bad_sig")
	}
	key, err := a.shareSecret(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share secret unavailable")
		return nil
	}
	share := &albumShare{id: id}
	var revoked sql.NullInt64
	var password sql.NullString
	err = a.db.Reader.QueryRowContext(r.Context(), `SELECT s.album_id,s.created_at,s.expires_at,s.revoked_at,s.password,s.live,s.last_id,a.name
		FROM tgdl_album_shares s JOIN tgdl_albums a ON a.id=s.album_id WHERE s.id=?`, id).
		Scan(&share.album, &share.created, &share.expires, &revoked, &password, &share.live, &share.lastID, &share.name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, http.StatusInternalServerError, "Share read failed")
		return nil
	}
	switch {
	case err != nil:
		return refuse("not_found")
	case !hmac.Equal([]byte(r.PathValue("token")), []byte(albumShareToken(key, id, share.expires))):
		return refuse("bad_sig")
	case revoked.Valid:
		return refuse("revoked")
	case share.expires != 0 && share.expires <= time.Now().Unix():
		return refuse("expired")
	}
	share.password = password.String
	if unlocked && share.password != "" {
		cookie, err := r.Cookie(share.cookie())
		if err != nil || !hmac.Equal([]byte(cookie.Value), []byte(share.openedBy(key))) {
			return refuse("password")
		}
	}
	return share
}

func (s *albumShare) cookie() string { return fmt.Sprintf("tgdl_album_%d", s.id) }

func (s *albumShare) openedBy(key []byte) string {
	return shareMAC(key, "albumopen|%d|%s", s.id, s.password)
}

func (a *App) handleShareUnlock(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	share := a.openAlbumShare(w, r, false)
	if share == nil {
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	given, _ := body["password"].(string)
	var hash auth.PasswordHash
	if share.password != "" && (json.Unmarshal([]byte(share.password), &hash) != nil || len(given) > 1000 || !auth.VerifyPassword(given, hash)) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Wrong password", "code": "wrong_password"})
		return
	}
	key, err := a.shareSecret(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share secret unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: share.cookie(), Value: share.openedBy(key), Path: "/share/album/" + r.PathValue("token"), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestScheme(r) == "https"})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// sharedFiles asks the library with a request of its own: what the visitor
// writes into the address must not widen what is found.
func (a *App) sharedFiles(ctx context.Context, share *albumShare, q galleryQuery) ([]map[string]any, int64, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil, 0, err
	}
	q.album = share.album
	if !share.live {
		q.addedBy, q.upTo = share.created, share.lastID
	}
	return a.queryGalleryFiles(r, q)
}

// sharedFile is the file of a request, or nil after answering why not.
func (a *App) sharedFile(w http.ResponseWriter, r *http.Request, share *albumShare) map[string]any {
	id, err := strconv.ParseInt(r.PathValue("file"), 10, 64)
	if err != nil || id <= 0 {
		writeText(w, r, http.StatusNotFound, "File not found")
		return nil
	}
	files, _, err := a.sharedFiles(r.Context(), share, galleryQuery{file: id, limit: 1})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share read failed")
		return nil
	}
	if len(files) == 0 {
		writeText(w, r, http.StatusNotFound, "File not found")
		return nil
	}
	return files[0]
}

func (a *App) handleSharedFiles(w http.ResponseWriter, r *http.Request, share *albumShare) {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 || page > 1e6 {
		page = 1
	}
	q := galleryQuery{limit: sharedPage, offset: (page - 1) * sharedPage}
	var size int64
	if page == 1 {
		q.bytes = &size
	}
	files, total, err := a.sharedFiles(r.Context(), share, q)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share read failed")
		return
	}
	// Never where a file came from: no chat, caption or link to the post.
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]any{"id": f["id"], "name": f["name"], "type": f["type"], "size": f["size"], "duration": f["duration"]})
	}
	answer := map[string]any{"name": share.name, "files": out, "total": total, "more": page*sharedPage < int(total)}
	if page == 1 {
		answer["bytes"] = size
		_, _ = a.db.Writer.ExecContext(r.Context(), `UPDATE tgdl_album_shares SET access_count=access_count+1,last_accessed_at=? WHERE id=?`, time.Now().UnixMilli(), share.id)
	}
	writeJSON(w, http.StatusOK, answer)
}

func (a *App) handleSharedThumb(w http.ResponseWriter, r *http.Request, share *albumShare) {
	file := a.sharedFile(w, r, share)
	if file == nil {
		return
	}
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(r.Context()); err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	a.thumbOf(w, r, file["id"].(int64))
}

func (a *App) openLibraryFile(ctx context.Context, rel string) (*os.File, error) {
	f, err := openMedia(a.downloadsDir, rel)
	if err != nil {
		f, err = a.openArchived(ctx, rel)
	}
	return f, err
}

func (a *App) handleSharedFile(w http.ResponseWriter, r *http.Request, share *albumShare) {
	file := a.sharedFile(w, r, share)
	if file == nil {
		return
	}
	f, err := a.openLibraryFile(r.Context(), toString(file["fullPath"]))
	if err != nil {
		writeText(w, r, http.StatusNotFound, "File not found")
		return
	}
	defer f.Close()
	name := sharedName(file)
	// Only what a browser shows as media opens in place. A web page or a
	// drawing with a script in it must not run at the dashboard's address.
	disposition := "attachment"
	switch kind := strings.ToLower(filepath.Ext(name)); toString(file["type"]) {
	case "images", "videos", "audio", "stickers":
		if kind != ".svg" && kind != ".html" && kind != ".htm" && kind != ".xhtml" && kind != ".xml" && !truthy(r.URL.Query().Get("download")) {
			disposition = "inline"
		}
	}
	w.Header().Set("Content-Disposition", disposition+`; filename="`+strings.ReplaceAll(asciiFileName(name), `"`, "_")+`"; filename*=UTF-8''`+encodeFileComponent(name))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = front.ServeContent(w, r, f, name)
}

// handleSharedPlayable is handlePlayable for a video of the album. What is
// missing on the server is not the visitor's business.
func (a *App) handleSharedPlayable(w http.ResponseWriter, r *http.Request, share *albumShare) {
	file := a.sharedFile(w, r, share)
	if file == nil {
		return
	}
	if toString(file["type"]) != "videos" {
		writeText(w, r, http.StatusNotFound, "File not found")
		return
	}
	answer := a.askPlayable(file["id"].(int64), toString(file["fullPath"]), false)
	if answer["state"] == playableNo && answer["reason"] != playableNoPicture {
		answer["reason"] = playableFailed
	}
	writeJSON(w, http.StatusOK, answer)
}

func (a *App) handleSharedPlayableFile(w http.ResponseWriter, r *http.Request, share *albumShare) {
	if file := a.sharedFile(w, r, share); file != nil {
		a.servePlayable(w, r, file["id"].(int64))
	}
}

func sharedName(file map[string]any) string {
	name := strings.NewReplacer("/", "_", "\\", "_", "\r", "_", "\n", "_").Replace(toString(file["name"]))
	if name == "" || name == "." || name == ".." {
		name = fmt.Sprintf("file-%d", file["id"])
	}
	return name
}

// handleSharedZip writes the album as it reads it, so its size does not matter.
func (a *App) handleSharedZip(w http.ResponseWriter, r *http.Request, share *albumShare) {
	name := strings.Trim(strings.Map(func(c rune) rune {
		if c < 32 || strings.ContainsRune(`<>:"/\|?*`, c) {
			return '_'
		}
		return c
	}, share.name), " .")
	if name == "" {
		name = "album"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+asciiFileName(name)+`.zip"; filename*=UTF-8''`+encodeFileComponent(name)+`.zip`)
	if r.Method == http.MethodHead {
		return
	}
	zw := zip.NewWriter(w)
	names, seen := newZipNames(), map[int64]bool{}
	var missing []string
	const at = 500
	for offset := 0; ; offset += at {
		files, _, err := a.sharedFiles(r.Context(), share, galleryQuery{limit: at, offset: offset})
		if err != nil {
			panic(http.ErrAbortHandler) // the visitor sees a failed download, not a short one
		}
		for _, file := range files {
			id := file["id"].(int64)
			if seen[id] {
				continue // files that came in meanwhile moved the pages
			}
			seen[id] = true
			f, err := a.openLibraryFile(r.Context(), toString(file["fullPath"]))
			if err != nil {
				missing = append(missing, sharedName(file))
				continue
			}
			err = addToZip(zw, names.unique("", sharedName(file)), f)
			_ = f.Close()
			if err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		if len(files) < at {
			break
		}
	}
	if len(missing) > 0 {
		if note, err := zw.Create(names.unique("", "missing.txt")); err == nil {
			_, _ = io.WriteString(note, strings.Join(missing, "\r\n")+"\r\n")
		}
	}
	if zw.Close() != nil {
		panic(http.ErrAbortHandler)
	}
}

func addToZip(zw *zip.Writer, name string, f *os.File) error {
	header := &zip.FileHeader{Name: name, Method: zip.Store}
	if info, err := f.Stat(); err == nil {
		header.SetModTime(info.ModTime())
	}
	entry, err := zw.CreateHeader(header)
	if err == nil {
		_, err = io.Copy(entry, f)
	}
	return err
}

// zipNames gives files of the same name different ones: photo (1).jpg.
type zipNames map[string]int

func newZipNames() zipNames { return zipNames{} }

func (z zipNames) unique(folder, base string) string {
	name, ext := folder+base, filepath.Ext(base)
	for z[strings.ToLower(name)] > 0 {
		z[strings.ToLower(folder+base)]++
		name = fmt.Sprintf("%s%s (%d)%s", folder, strings.TrimSuffix(base, ext), z[strings.ToLower(folder+base)]-1, ext)
	}
	z[strings.ToLower(name)]++
	return name
}
