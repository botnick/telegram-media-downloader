package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// Per-message media actions (#147): download or redownload one message's
// media from Telegram, verify the local copy of a catalog entry, and the
// t.me link of the original message.
//
// Downloads go through the same durable queue as a pasted message link
// (acceptMessageURL with repair), so the result lands on the message's own
// downloads row (UNIQUE(group_id,message_id)): the row keeps its id, pin,
// tags and other metadata. A redownload writes the new file under a new
// name and the library only queues the old file for removal once the row
// points at the new one.
func registerMessageMediaRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("POST /api/messages/download", a.requireAdmin(http.HandlerFunc(a.handleMessagesDownload)))
	mux.Handle("POST /api/downloads/{id}/verify", a.requireAdmin(http.HandlerFunc(a.handleDownloadVerify)))
}

// maxMessageDownloads caps one request: every item opens its own Telegram
// read, like a pasted link.
const maxMessageDownloads = 50

var telegramUsernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)

// telegramMessageLink is the t.me address of a message, or "" when Telegram
// has none: only channels and supergroups (marked "-100…" IDs) have message
// links.
// A public username gives the link anyone can open; otherwise the t.me/c/
// form opens for members. A forum topic other than General adds its ID.
func telegramMessageLink(groupID, username string, messageID, topicID int64) string {
	if messageID <= 0 || messageID >= telegram.StoryKeyBase || messageID > 1<<31-1 {
		return ""
	}
	// Marked channel IDs are -(1e12 + channel ID).
	marked, err := strconv.ParseInt(strings.TrimSpace(groupID), 10, 64)
	if err != nil || marked >= -1000000000000 || marked == math.MinInt64 {
		return ""
	}
	channel := strconv.FormatInt(-marked-1000000000000, 10)
	path := strconv.FormatInt(messageID, 10)
	if topicID > generalTopicID && topicID <= 1<<31-1 {
		path = strconv.FormatInt(topicID, 10) + "/" + path
	}
	if username = strings.TrimPrefix(strings.TrimSpace(username), "@"); telegramUsernamePattern.MatchString(username) {
		return "https://t.me/" + username + "/" + path
	}
	return "https://t.me/c/" + channel + "/" + path
}

// chatUsername is the public username saved for a configured chat, if any.
func chatUsername(cfg map[string]any, groupID string) string {
	if group := configuredGroups(cfg)[groupID]; group != nil {
		return toString(group["username"])
	}
	return ""
}

type messageDownloadItem struct {
	GroupID   string
	MessageID int64
}

func (it *messageDownloadItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		GroupID   json.Number `json:"groupId"`
		MessageID json.Number `json:"messageId"`
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		// A quoted group ID is the usual shape; json.Number accepts it too.
		return err
	}
	it.GroupID = strings.TrimSpace(raw.GroupID.String())
	id, err := strconv.ParseInt(strings.TrimSpace(raw.MessageID.String()), 10, 64)
	if err != nil {
		return errors.New("messageId must be a whole number")
	}
	it.MessageID = id
	return nil
}

// messageDownloadRow is the catalog entry of a message, if it has one.
type messageDownloadRow struct {
	id       int64
	path     sql.NullString
	archived bool
	fileType string
}

func (a *App) messageDownloadRow(ctx context.Context, groupID string, messageID int64) (*messageDownloadRow, error) {
	var row messageDownloadRow
	err := a.db.Reader.QueryRowContext(ctx, `SELECT id,file_path,archive_location IS NOT NULL,COALESCE(file_type,'') FROM downloads WHERE group_id=? AND message_id=?`, groupID, messageID).
		Scan(&row.id, &row.path, &row.archived, &row.fileType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// localFilePresent reports whether a catalog path names a readable,
// non-empty regular file in the downloads folder (or where an absolute
// custom path points).
func (a *App) localFilePresent(stored string) bool {
	abs, ok := integrityTarget(a.downloadsDir, stored)
	if !ok {
		return false
	}
	st, err := os.Stat(abs)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

// POST /api/messages/download {items:[{groupId,messageId}], redownload}
//
// Download: a message whose media already has a file on disk is reported
// "present" and not queued again. Redownload: the file is verified first
// (as POST /api/downloads/{id}/verify); an intact file is reported "intact"
// and not queued. Only a missing, empty, wrong-size or hash-mismatched file
// is queued; the library then rejects it as a reuse candidate and fetches
// a fresh copy.
func (a *App) handleMessagesDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items      []messageDownloadItem `json:"items"`
		GroupID    json.Number           `json:"groupId"`
		MessageID  json.Number           `json:"messageId"`
		Redownload bool                  `json:"redownload"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	items := body.Items
	if len(items) == 0 && body.GroupID != "" {
		id, err := strconv.ParseInt(body.MessageID.String(), 10, 64)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "messageId must be a whole number")
			return
		}
		items = []messageDownloadItem{{GroupID: strings.TrimSpace(body.GroupID.String()), MessageID: id}}
	}
	if len(items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Provide items")
		return
	}
	if len(items) > maxMessageDownloads {
		writeJSONError(w, http.StatusBadRequest, "At most "+strconv.Itoa(maxMessageDownloads)+" messages may be submitted at once")
		return
	}
	done, ok := a.beginMaintenance()
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Server is shutting down")
		return
	}
	defer done()
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	defer cancel()
	r = r.WithContext(ctx)

	results := make([]map[string]any, 0, len(items))
	seen := map[string]bool{}
	var pending []int // indexes of results that need Telegram
	for _, it := range items {
		result := map[string]any{"groupId": it.GroupID, "messageId": it.MessageID, "ok": false}
		results = append(results, result)
		key := it.GroupID + ":" + strconv.FormatInt(it.MessageID, 10)
		switch {
		case it.GroupID == "" || it.MessageID <= 0:
			result["status"], result["code"], result["error"] = "error", "NOT_LINKED", "Not linked to a Telegram message"
			continue
		case it.MessageID >= telegram.StoryKeyBase:
			result["status"], result["code"], result["error"] = "error", "STORY", "Stories can't be downloaded again from here"
			continue
		case it.MessageID > 1<<31-1:
			result["status"], result["code"], result["error"] = "error", "NOT_LINKED", "Not a Telegram message ID"
			continue
		case seen[key]:
			result["status"], result["code"], result["error"] = "error", "DUPLICATE", "Listed twice in this request"
			continue
		}
		seen[key] = true
		row, err := a.messageDownloadRow(ctx, it.GroupID, it.MessageID)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database query failed")
			return
		}
		if row != nil {
			result["id"] = row.id
			stored := strings.ReplaceAll(row.path.String, "\\", "/")
			switch {
			case row.archived:
				result["status"], result["code"], result["error"] = "error", "ARCHIVED", "This file was moved to an archive location; restore it from Storage instead"
				continue
			case row.fileType == "stories":
				result["status"], result["code"], result["error"] = "error", "STORY", "Stories can't be downloaded again from here"
				continue
			case strings.Contains(stored, "_clusterref/"):
				result["status"], result["code"], result["error"] = "error", "REMOTE", "This file is kept on another cluster node"
				continue
			case !body.Redownload && row.path.Valid && a.localFilePresent(stored):
				result["ok"], result["status"] = true, "present"
				continue
			}
			if body.Redownload && row.path.Valid && stored != "" {
				// Check the file first: an intact one is not fetched again.
				// Intact = the stored SHA-256 matches, or (no hash on record)
				// the size matches what Telegram reported.
				v, err := a.verifyDownload(ctx, row.id)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					writeJSONError(w, http.StatusInternalServerError, "file check failed")
					return
				}
				switch {
				case v.OK && (v.HashChecked || v.telegramSized):
					result["ok"], result["status"], result["hashChecked"] = true, "intact", v.HashChecked
					continue
				case v.Status == verifyUnreadable:
					result["status"], result["code"], result["error"] = "error", "UNREADABLE", "The current file could not be read; check the disk before downloading again"
					continue
				}
				result["verify"] = v.Status
				// Drop the cached hash of the old file so the library reads
				// it again before trusting it, instead of a size/mtime match.
				if _, err := a.db.Writer.ExecContext(ctx, `DELETE FROM tgdl_verified_media WHERE path=?`, row.path.String); err != nil {
					writeJSONError(w, http.StatusInternalServerError, "database update failed")
					return
				}
			}
		}
		pending = append(pending, len(results)-1)
	}
	if len(pending) > 0 {
		if code, msg := a.messageDownloadReady(ctx); code != 0 {
			for _, i := range pending {
				results[i]["status"], results[i]["error"] = "error", msg
			}
			writeJSON(w, code, map[string]any{"error": msg, "results": results})
			return
		}
		epoch, err := a.urlPurgeCheckpoint()
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		defer a.startHistoryDrain(true)
		for _, i := range pending {
			result := results[i]
			link := telegram.MessageLink{ChatRef: result["groupId"].(string), MessageID: int(result["messageId"].(int64))}
			scratch := map[string]any{}
			err := a.acceptMessageURL(r, link, scratch, epoch)
			if code, ok := scratch["code"]; ok {
				result["code"] = code
			}
			if err != nil {
				result["status"], result["error"] = "error", err.Error()
				continue
			}
			result["ok"] = true
			result["status"] = "queued"
			if scratch["ok"] != true {
				// The message is already waiting in the queue.
				result["status"] = "already_queued"
			}
			if t, ok := scratch["mediaType"]; ok {
				result["mediaType"] = t
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "results": results})
}

// messageDownloadReady checks what every Telegram read needs, like a pasted
// link: API credentials and at least one signed-in account.
func (a *App) messageDownloadReady(ctx context.Context) (int, string) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	api, _ := cfg["telegram"].(map[string]any)
	if number(api["apiId"], 0) <= 0 || strings.TrimSpace(toString(api["apiHash"])) == "" {
		return http.StatusInternalServerError, "Telegram API credentials not configured"
	}
	saved, err := telegram.SavedSessions(a.dataDir)
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	if len(saved) == 0 {
		return http.StatusConflict, "No Telegram accounts loaded"
	}
	return 0, ""
}

// Verify outcomes. Only "ok" means the file is intact as far as the
// catalog can tell; hashChecked says whether its SHA-256 was compared.
const (
	verifyOK           = "ok"
	verifyMissing      = "missing"       // no file at the catalog path
	verifyNotLocal     = "not_local"     // the entry has no local file path
	verifyEmpty        = "empty"         // zero bytes
	verifySizeMismatch = "size_mismatch" // size differs from Telegram's / the catalog's
	verifyHashMismatch = "hash_mismatch" // bytes differ from the catalog SHA-256
	verifyUnreadable   = "unreadable"    // the disk refused (permissions, I/O, unmounted share)
	verifyArchived     = "archived"      // moved to an archive location
	verifyRemote       = "remote"        // a cluster peer's copy
)

type verifyResult struct {
	ID            int64  `json:"id"`
	GroupID       string `json:"groupId"`
	MessageID     int64  `json:"messageId"`
	Status        string `json:"status"`
	OK            bool   `json:"ok"`
	Size          int64  `json:"size"`
	ExpectedSize  int64  `json:"expectedSize,omitempty"`
	HashChecked   bool   `json:"hashChecked"`
	CanRedownload bool   `json:"canRedownload"`
	TelegramLink  string `json:"telegramLink,omitempty"`
	Error         string `json:"error,omitempty"`
	// telegramSized: ExpectedSize is Telegram's own size for the media.
	telegramSized bool
}

// verifySlots bounds concurrent full-file hashing from the UI.
var verifySlots = make(chan struct{}, 2)

// POST /api/downloads/{id}/verify checks one catalog entry's file: present,
// non-empty, the size Telegram reported (or the catalog's when Telegram's is
// unknown) and, when the catalog has a SHA-256, the same bytes. Read only:
// nothing is pruned or rewritten.
func (a *App) handleDownloadVerify(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return
	}
	res, err := a.verifyDownload(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) verifyDownload(ctx context.Context, id int64) (verifyResult, error) {
	res := verifyResult{ID: id}
	var path, hash, fileType sql.NullString
	var fileSize, tgSize sql.NullInt64
	var archived bool
	err := a.db.Reader.QueryRowContext(ctx, `SELECT group_id,message_id,file_path,file_hash,file_size,telegram_media_size,COALESCE(file_type,''),archive_location IS NOT NULL FROM downloads WHERE id=?`, id).
		Scan(&res.GroupID, &res.MessageID, &path, &hash, &fileSize, &tgSize, &fileType, &archived)
	if err != nil {
		return res, err
	}
	linked := res.MessageID > 0 && res.MessageID < telegram.StoryKeyBase && fileType.String != "stories"
	if linked {
		cfg, _ := a.config.Load(ctx)
		res.TelegramLink = telegramMessageLink(res.GroupID, chatUsername(cfg, res.GroupID), res.MessageID, 0)
	}
	switch {
	case tgSize.Valid && tgSize.Int64 > 0:
		res.ExpectedSize, res.telegramSized = tgSize.Int64, true
	case fileSize.Valid && fileSize.Int64 > 0:
		res.ExpectedSize = fileSize.Int64
	}
	if !path.Valid || strings.TrimSpace(path.String) == "" {
		res.Status = verifyNotLocal
		if archived {
			res.Status = verifyArchived
		}
	} else if err := a.verifyFile(ctx, strings.ReplaceAll(path.String, "\\", "/"), hash.String, &res); err != nil {
		return res, err
	}
	res.OK = res.Status == verifyOK
	switch res.Status {
	case verifyMissing, verifyNotLocal, verifyEmpty, verifySizeMismatch, verifyHashMismatch:
		res.CanRedownload = linked
	}
	return res, nil
}

// verifyFile sets res.Status (and Size, HashChecked, Error) for the file at
// a catalog path. Only a cancelled request is an error.
func (a *App) verifyFile(ctx context.Context, stored, want string, res *verifyResult) error {
	abs, ok := integrityTarget(a.downloadsDir, stored)
	if !ok {
		res.Status = verifyRemote
		return nil
	}
	st, err := os.Stat(abs)
	switch {
	case err != nil && fileGone(err):
		res.Status = verifyMissing
		return nil
	case err != nil:
		res.Status, res.Error = verifyUnreadable, err.Error()
		return nil
	case !st.Mode().IsRegular():
		res.Status = verifyUnreadable
		return nil
	}
	res.Size = st.Size()
	if res.Size <= 0 {
		res.Status = verifyEmpty
		return nil
	}
	if res.ExpectedSize > 0 && res.Size != res.ExpectedSize {
		res.Status = verifySizeMismatch
		return nil
	}
	want = strings.TrimSpace(want)
	if want == "" {
		res.Status = verifyOK
		return nil
	}
	select {
	case verifySlots <- struct{}{}:
		defer func() { <-verifySlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	f, err := os.Open(abs)
	if err != nil {
		res.Status, res.Error = verifyUnreadable, err.Error()
		if fileGone(err) {
			res.Status, res.Error = verifyMissing, ""
		}
		return nil
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, contextReader{ctx, f}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res.Status, res.Error = verifyUnreadable, err.Error()
		return nil
	}
	res.HashChecked = true
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
		res.Status = verifyHashMismatch
		return nil
	}
	res.Status = verifyOK
	return nil
}
