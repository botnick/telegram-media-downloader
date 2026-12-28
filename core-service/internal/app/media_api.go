package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/front"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

func registerMediaRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("/files/{path...}", a.requireSession(http.HandlerFunc(a.handleFile)))
	mux.Handle("GET /api/files/token", a.requireSession(http.HandlerFunc(a.handleFileToken)))
	mux.Handle("GET /api/thumbs/{id}", a.requireSession(http.HandlerFunc(a.handleThumb)))
	mux.Handle("GET /api/seekbar/meta/{id}", a.requireSession(http.HandlerFunc(a.handleSeekbarMeta)))
	mux.Handle("GET /api/seekbar/sprite/{id}", a.requireSession(http.HandlerFunc(a.handleSeekbarSprite)))
	mux.Handle("GET /photos/{id}", a.requireSession(http.HandlerFunc(a.handlePhoto)))
	mux.Handle("GET /api/groups/{id}/photo", a.requireSession(http.HandlerFunc(a.handleGroupPhoto)))
}

func (a *App) handleFile(w http.ResponseWriter, r *http.Request) {
	// ServeMux has already decoded the path variable once. Decoding again
	// rejects literal percent filenames and changes encoded filename bytes.
	decoded := r.PathValue("path")
	if !utf8.ValidString(decoded) || strings.ContainsRune(decoded, 0) {
		fileText(w, r, http.StatusBadRequest, "Bad request")
		return
	}
	rel, ok := normalizeDecodedFilePath(decoded)
	if !ok {
		fileText(w, r, http.StatusForbidden, "Forbidden")
		return
	}
	if rel == "" {
		writeNotFound(w, r)
		return
	}
	if strings.HasPrefix(rel, "_clusterref/") {
		a.handleClusterFile(w, r, rel)
		return
	}
	if peer := strings.TrimSpace(r.URL.Query().Get("peer")); peer != "" {
		sess, _ := auth.SessionFromContext(r.Context())
		if sess.Role == "guest" {
			fileText(w, r, http.StatusForbidden, "Forbidden")
			return
		}
		a.proxyClusterFile(w, r, peer, rel)
		return
	}
	f, err := openMedia(a.downloadsDir, rel)
	if err != nil {
		// An archived entry is served from its archive location while that
		// drive is connected.
		f, err = a.openArchived(r.Context(), rel)
	}
	if err != nil {
		a.autoPruneMissingFile(r, rel)
		fileText(w, r, http.StatusNotFound, "File not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fileText(w, r, http.StatusNotFound, "File not found")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=2592000, immutable")
	w.Header().Del("Vary")
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disposition = "inline"
	}
	name := info.Name()
	w.Header().Set("Content-Disposition", disposition+`; filename="`+asciiFileName(name)+`"; filename*=UTF-8''`+encodeFileComponent(name))
	_, _ = front.ServeContent(w, r, f, name)
}

func (a *App) handleFileToken(w http.ResponseWriter, r *http.Request) {
	sess, ok := auth.SessionFromContext(r.Context())
	if !ok || (sess.Role != "admin" && sess.Role != "guest") {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	exp := time.Now().Add(15 * time.Minute).Unix()
	key, err := a.shareSecret(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Share secret unavailable")
		return
	}
	token := fileToken(key, sess.Role, exp)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "exp": exp})
}

func (a *App) fileTokenRole(ctx context.Context, token string) (string, bool) {
	if strings.TrimSpace(token) == "" {
		return "", false
	}
	key, err := a.shareSecret(ctx)
	if err != nil {
		return "", false
	}
	return front.FileTokenRole(key, token)
}

func fileToken(key []byte, role string, exp int64) string {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "filetoken:%s|%d", role, exp)
	return strconv.FormatInt(exp, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func normalizeDecodedFilePath(dec string) (string, bool) {
	clean := path.Clean(strings.ReplaceAll(dec, "\\", "/"))
	for strings.HasPrefix(clean, "data/downloads/") {
		clean = strings.TrimPrefix(clean, "data/downloads/")
	}
	if clean == "." || clean == "" {
		return "", true
	}
	if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func asciiFileName(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '_'
		}
		return r
	}, name)
}

func encodeFileComponent(name string) string {
	return url.PathEscape(name)
}

func fileText(w http.ResponseWriter, r *http.Request, status int, body string) {
	w.Header().Set("Cache-Control", "private, max-age=2592000, immutable")
	w.Header().Del("Vary")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", weakETag([]byte(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}

func fileMountNotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, max-age=2592000, immutable")
	w.Header().Del("Vary")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = fmt.Fprintf(w, "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>Cannot %s /files/</pre>\n</body>\n</html>\n", r.Method)
	}
}

func (a *App) autoPruneMissingFile(r *http.Request, rel string) {
	// With archive locations configured the file may have been moved to
	// one; the integrity sweep checks them before it forgets an entry.
	if locations, err := a.archiveLocations(r.Context()); err != nil || len(locations) > 0 {
		return
	}
	// Rows outside the media root (custom Node download paths) are never
	// proof that a file was deleted.
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return
	}
	var count int
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM downloads WHERE REPLACE(file_path,char(92),'/')=?`, filepath.ToSlash(rel)).Scan(&count); err != nil || count == 0 {
		return
	}
	if _, err := os.Stat(filepath.Dir(filepath.Join(a.downloadsDir, filepath.FromSlash(rel)))); err != nil {
		return
	}
	if _, err := a.deleteByWhere(r, `REPLACE(file_path,char(92),'/')=?`, filepath.ToSlash(rel)); err == nil {
		a.hub.Broadcast(ws.Event{Type: "file_deleted", Flat: true, Payload: map[string]any{"path": filepath.ToSlash(rel), "autoPruned": true}})
	}
}

// renderGalleryThumb tries each decoder in turn. Videos seek to 1 s first and
// then the first frame (clips shorter than a second have nothing at 1 s);
// stills never seek: ffmpeg "succeeds" past the end of a single image and
// writes an 8-byte non-WebP stub.
func renderGalleryThumb(ctx context.Context, source, tmp string, accels []string, video bool) bool {
	seeks := [][]string{nil}
	if video {
		seeks = [][]string{{"-ss", "1"}, nil}
	}
	bin := seekbar.FFmpegPath()
	if bin == "" {
		return false
	}
	for _, hw := range accels {
		for _, seek := range seeks {
			_ = os.Remove(tmp)
			args := []string{"-hide_banner", "-loglevel", "error"}
			if hw != "" {
				args = append(args, "-hwaccel", hw)
			}
			args = append(args, seek...)
			args = append(args, "-i", source, "-frames:v", "1", "-an", "-vf", "scale='min(320,iw)':-1:flags=fast_bilinear", "-pix_fmt", "yuv420p", "-c:v", "libwebp", "-quality", "62", "-compression_level", "6", "-f", "webp", "-y", tmp)
			if _, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err == nil && thumbFileNonEmpty(tmp) {
				return true
			}
			if ctx.Err() != nil {
				_ = os.Remove(tmp)
				return false
			}
		}
	}
	_ = os.Remove(tmp)
	return false
}

// thumbMissCache remembers sources ffmpeg could not turn into a thumbnail
// (a damaged video, an animated .tgs sticker) so that every later view of the
// tile does not run ffmpeg again. An entry holds until the file changes.
type thumbMissCache struct {
	mu   sync.Mutex
	seen map[int64]thumbMiss
}

type thumbMiss struct {
	size    int64
	modTime time.Time
}

const thumbMissMax = 20000

func (c *thumbMissCache) known(id int64, source string) bool {
	c.mu.Lock()
	miss, ok := c.seen[id]
	c.mu.Unlock()
	if !ok {
		return false
	}
	st, err := os.Stat(source)
	if err == nil && st.Size() == miss.size && st.ModTime().Equal(miss.modTime) {
		return true
	}
	c.mu.Lock()
	delete(c.seen, id)
	c.mu.Unlock()
	return false
}

func (c *thumbMissCache) add(id int64, source string) {
	st, err := os.Stat(source)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil || len(c.seen) >= thumbMissMax {
		c.seen = make(map[int64]thumbMiss)
	}
	c.seen[id] = thumbMiss{size: st.Size(), modTime: st.ModTime()}
}

func (a *App) handleThumb(w http.ResponseWriter, r *http.Request) {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(r.Context()); err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	idText := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 || idText == "" {
		writeText(w, r, http.StatusBadRequest, "Bad id")
		return
	}
	a.thumbOf(w, r, id)
}

// thumbOf sends the thumbnail of a file; the caller holds mediaMu.
func (a *App) thumbOf(w http.ResponseWriter, r *http.Request, id int64) {
	var stored, kind, archLoc, archRel string
	err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(file_path,''), COALESCE(file_type,''), COALESCE(archive_location,''), COALESCE(archive_path,'') FROM downloads WHERE id=?`, id).Scan(&stored, &kind, &archLoc, &archRel)
	// An archived entry keeps its thumbnail: a cached one is served even
	// while the drive is disconnected, and a new one is rendered from the
	// archive copy while it is connected.
	root := a.downloadsDir
	if err == nil && stored == "" && archLoc != "" && archRel != "" {
		stored = archRel
		if l, lerr := a.archiveLocation(r.Context(), archLoc); lerr == nil && archiveLocationOnline(l) {
			root = l.Path
		} else {
			root = ""
		}
	}
	if err != nil {
		stored = ""
	}
	a.serveThumb(w, r, id, root, stored, kind)
}

// serveThumb sends the cached thumbnail of a file, or makes it first. Without
// a root only a cached one is served.
func (a *App) serveThumb(w http.ResponseWriter, r *http.Request, id int64, root, stored, kind string) {
	if !thumbnailKind(kind) || stored == "" {
		w.Header().Set("Cache-Control", "no-store")
		writeText(w, r, http.StatusNotFound, "No thumb")
		return
	}
	key := sha256.Sum256([]byte(strconv.FormatInt(id, 10) + ":320"))
	thumbDir := filepath.Join(a.dataDir, "thumbs")
	name := hex.EncodeToString(key[:])[:32] + ".webp"
	thumbPath := filepath.Join(thumbDir, name)
	if !thumbFileNonEmpty(thumbPath) {
		if root == "" {
			w.Header().Set("Cache-Control", "no-store")
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		f, openErr := openMedia(root, stored)
		if openErr != nil {
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		source := filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(stored, "\\", "/")))
		_ = f.Close()
		if mkErr := os.MkdirAll(thumbDir, 0o700); mkErr != nil {
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		if a.thumbMisses.known(id, source) {
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		tmp := thumbPath + fmt.Sprintf(".tmp-%d", os.Getpid())
		_ = os.Remove(tmp)
		accels := []string{""}
		if kind == "video" {
			if hw := a.thumbHWAccel(r.Context()); hw != "" {
				// A backend that fails on this host falls back to the CPU.
				accels = []string{hw, ""}
			}
		}
		if !renderGalleryThumb(r.Context(), source, tmp, accels, kind == "video") {
			if r.Context().Err() == nil {
				a.thumbMisses.add(id, source)
			}
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		if !thumbFileNonEmpty(tmp) {
			_ = os.Remove(tmp)
			writeText(w, r, http.StatusNotFound, "No thumb")
			return
		}
		if renameErr := os.Rename(tmp, thumbPath); renameErr != nil {
			_ = os.Remove(tmp)
		}
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		writeText(w, r, http.StatusNotFound, "No thumb")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeText(w, r, http.StatusNotFound, "No thumb")
		return
	}
	w.Header().Set("Cache-Control", thumbCacheControl(r))
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Content-Type", "image/webp")
	etag := `"thumb-` + strconv.FormatInt(id, 10) + `-320-` + strconv.FormatInt(st.ModTime().UnixMilli(), 10) + `"`
	lastModified := st.ModTime().UTC().Format(http.TimeFormat)
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", lastModified)
	if r.Header.Get("If-None-Match") == etag || r.Header.Get("If-Modified-Since") == lastModified {
		w.Header().Del("Accept-Ranges")
		writeThumbNotModified(w)
		return
	}
	_, _ = front.ServeContent(w, r, f, name)
}

// thumbCacheControl lets touch dashboards ask for lean thumbnails
// (?lean=1). WebKit keeps every cacheable image it has decoded in memory,
// so a long gallery scroll got the iOS tab killed and reloaded.
func thumbCacheControl(r *http.Request) string {
	if r.URL.Query().Get("lean") == "1" {
		return "no-store"
	}
	return "private, max-age=3600, stale-while-revalidate=2592000"
}

func writeThumbNotModified(w http.ResponseWriter) {
	// net/http suppresses Content-Type on 304 by design, while the released
	// dashboard contract keeps image/webp for cache clients. Hijack only this
	// empty response so the wire headers remain exact; all normal transfers
	// continue through the standard writer.
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	defer conn.Close()
	h := w.Header().Clone()
	h.Set("Content-Type", "image/webp")
	h.Set("Connection", "close")
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 304 Not Modified\r\n")
	_ = h.Write(conn)
	_, _ = fmt.Fprint(conn, "\r\n")
}

func thumbnailKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "photo", "image", "sticker", "video", "audio":
		return true
	default:
		return false
	}
}

// thumbFileNonEmpty reports whether name holds a real WebP (RIFF....WEBP).
// Older releases cached 8-byte stubs for photos; those are regenerated.
func thumbFileNonEmpty(name string) bool {
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() < 12 {
		return false
	}
	var head [12]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	return string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP"
}

func (a *App) handlePhoto(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("Vary")
	id := strings.TrimSpace(r.PathValue("id"))
	id = strings.TrimSuffix(id, ".jpg")
	if id == "" || strings.ContainsAny(id, `/\\.`) {
		writeNotFound(w, r)
		return
	}
	f, err := openMedia(filepath.Join(a.dataDir, "photos"), id+".jpg")
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=86400, stale-while-revalidate=604800")
		writeNotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=86400, stale-while-revalidate=604800")
		writeNotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400, stale-while-revalidate=604800")
	w.Header().Set("ETag", `W/"`+strconv.FormatInt(info.Size(), 16)+`-`+strconv.FormatInt(info.ModTime().UnixMilli(), 16)+`"`)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	if r.Header.Get("If-None-Match") == w.Header().Get("ETag") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func writeGroupPhotoNotFound(w http.ResponseWriter) {
	writeGroupPhotoText(w, http.StatusNotFound, "Not found")
}

func writeGroupPhotoText(w http.ResponseWriter, status int, message string) {
	body := []byte(message)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", weakETag(body))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (a *App) handleGroupPhoto(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || strings.ContainsAny(id, `/\\.`) || (!chatIDPattern.MatchString(id) && !strings.HasPrefix(id, "unknown:")) {
		writeGroupPhotoText(w, http.StatusBadRequest, "Invalid id")
		return
	}
	if strings.HasPrefix(id, "unknown:") {
		writeGroupPhotoText(w, http.StatusNotFound, "No photo for synthetic group id")
		return
	}
	f, err := openMedia(filepath.Join(a.dataDir, "photos"), id+".jpg")
	if os.IsNotExist(err) {
		if session, ok := auth.SessionFromContext(r.Context()); ok && session.Role == "admin" {
			if found, fetchErr := a.ensureDialogPhoto(r.Context(), id); fetchErr == nil && found {
				f, err = openMedia(filepath.Join(a.dataDir, "photos"), id+".jpg")
			} else if fetchErr != nil && a.output != nil && !errors.Is(fetchErr, engine.ErrEngineNotRunning) {
				fmt.Fprintf(a.output, "Telegram profile photo unavailable: %v\n", fetchErr)
			}
		}
	}
	if err != nil {
		writeGroupPhotoNotFound(w)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeGroupPhotoNotFound(w)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400, stale-while-revalidate=604800")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("ETag", `W/"`+strconv.FormatInt(info.Size(), 16)+`-`+strconv.FormatInt(info.ModTime().UnixMilli(), 16)+`"`)
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
