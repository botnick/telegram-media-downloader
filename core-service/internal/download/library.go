package download

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// Item describes one fresh Telegram message. The stable media identity is
// independent of its message, group and filename; each message retains its own
// catalog row even when several messages reuse the same physical file.
type Item struct {
	GroupID    string
	GroupName  string
	MessageID  int64
	Name       string
	Type       string
	Identity   telegram.MediaIdentity
	Facts      telegram.MediaFacts
	TTLSeconds int // self-destruct timer of the source media, 0 when none
	// TopicID and TopicName: the forum topic of the message (0 and "" outside
	// forums). Layout places files: LayoutChatType (default),
	// LayoutChatTopicType or LayoutChatTypeTopic. Topic layouts only apply
	// when TopicID is set.
	TopicID   int64
	TopicName string
	Layout    string
	// TopicFolder, when set, is the folder already used for this topic, so
	// a renamed topic keeps writing into one folder.
	TopicFolder string
	// Template names the file (names.go); empty: the name on Telegram with the
	// message ID and random letters.
	Template string
	// SkipDuplicates: media already in the library under another message is
	// not catalogued again. Reposts and forwards of one photo or clip
	// otherwise each became an entry pointing at the same file.
	SkipDuplicates bool
	// Post is when and with which words the file was posted.
	Post       Post
	generation int64
}

// Post is what a file's Telegram message says about it. An album has its
// words on one message; CaptionID is the message Caption was read from.
type Post struct {
	Date      int // unix seconds, 0 when unknown
	AlbumID   int64
	Caption   string
	CaptionID int64
	Reactions int // kept only with a Date
	Views     int
}

type Record struct {
	ID         int64
	Path       string
	SHA256     string
	Reused     bool
	SkipReason string
	// Skipped: the media was already catalogued for another message, so no
	// entry was made for this one (Item.SkipDuplicates). ID is the existing
	// entry.
	Skipped bool
}

// Library uses the existing downloads table as its durable identity index.
// Only active transfers have in-memory entries, bounded by the worker limit.
// It shares the app's SQLite writer with deletion and cleanup.
type Library struct {
	writer, reader *sql.DB
	root           string
	dataDir        string
	mu             sync.Mutex
	flights        map[string]chan struct{}
	naming         sync.Mutex // from looking for a free name to taking it
	slots          chan struct{}
}

func NewLibrary(writer, reader *sql.DB, root string, workers int) (*Library, error) {
	configured, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return NewLibraryIn(writer, reader, filepath.Dir(configured), root, workers)
}

// NewLibraryIn keeps derived data (thumbs, seekbar) under dataDir even when
// the media root lives on another disk (TGDL_DOWNLOADS_DIR).
func NewLibraryIn(writer, reader *sql.DB, dataDir, root string, workers int) (*Library, error) {
	if writer == nil || reader == nil || root == "" || workers < 1 || workers > 64 {
		return nil, errors.New("invalid media library configuration")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &Library{writer: writer, reader: reader, root: root, dataDir: dataDir, flights: make(map[string]chan struct{}), slots: make(chan struct{}, workers)}, nil
}

// enter coalesces identity/content work, including wait cancellation. It does
// not retain completed IDs; completed media is looked up in SQLite next time.
func (l *Library) enter(ctx context.Context, key string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l.mu.Lock()
		if done, ok := l.flights[key]; ok {
			l.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				continue
			}
		}
		done := make(chan struct{})
		l.flights[key] = done
		l.mu.Unlock()
		return func() { l.mu.Lock(); delete(l.flights, key); close(done); l.mu.Unlock() }, nil
	}
}

func (l *Library) Ingest(ctx context.Context, item Item, client Client) (Record, error) {
	item.GroupID = strings.TrimSpace(item.GroupID)
	item.Identity.Kind = strings.ToLower(strings.TrimSpace(item.Identity.Kind))
	item.Identity.ID = strings.TrimSpace(item.Identity.ID)
	if !item.Identity.Valid() || item.GroupID == "" || item.MessageID <= 0 {
		return Record{}, ErrInvalidIdentity
	}
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
	case <-ctx.Done():
		return Record{}, ctx.Err()
	}
	messageRelease, err := l.enter(ctx, "message:"+item.GroupID+":"+strconv.FormatInt(item.MessageID, 10))
	if err != nil {
		return Record{}, err
	}
	defer messageRelease()
	if err := l.writer.QueryRowContext(ctx, `INSERT INTO tgdl_message_generations(group_id,message_id,generation) VALUES(?,?,1)
      ON CONFLICT(group_id,message_id) DO UPDATE SET generation=generation+1 RETURNING generation`, item.GroupID, item.MessageID).Scan(&item.generation); err != nil {
		return Record{}, err
	}
	// An entry moved to an archive location is kept on purpose: never fetch
	// it again because it is absent from the downloads folder.
	var archivedID int64
	switch err := l.reader.QueryRowContext(ctx, `SELECT id FROM downloads WHERE group_id=? AND message_id=? AND archive_location IS NOT NULL`, item.GroupID, item.MessageID).Scan(&archivedID); {
	case err == nil:
		return Record{ID: archivedID, Skipped: true, SkipReason: "archived"}, nil
	case !errors.Is(err, sql.ErrNoRows):
		return Record{}, err
	}
	release, err := l.enter(ctx, "identity:"+item.Identity.Key())
	if err != nil {
		return Record{}, err
	}
	defer release()
	if record, found, err := l.existing(ctx, item, `d.telegram_media_kind=? AND d.telegram_media_id=?`, item.Identity.Kind, item.Identity.ID); err != nil || found {
		if found {
			record.SkipReason = "telegram_media_match"
		}
		return record, err
	}
	if record, found, err := l.reuse(ctx, item, `d.telegram_media_kind=? AND d.telegram_media_id=? AND (d.telegram_media_size=? OR (d.telegram_media_size IS NULL AND d.file_size=?))`, item.Identity.Kind, item.Identity.ID, item.Identity.Size, item.Identity.Size); err != nil || found {
		return record, err
	}
	if client == nil {
		return Record{}, errors.New("Telegram download client is unavailable")
	}
	relative, err := l.reserve(ctx, item)
	if err != nil {
		return Record{}, err
	}
	digest := sha256.New()
	// The per-transfer handoff owns exactly one identity; the durable library
	// owns all cross-message coalescing and does not retain this temporary map.
	m := NewManager(hashClient{client, digest}, telegram.NewDedupIndex())
	// originalSum is the hash of Telegram's bytes when relabelling changed
	// the file; older library copies of the same upload carry that hash.
	var originalSum string
	if HEVCRelabelEnabled() {
		m.finalize = func(f *os.File) error {
			before := hex.EncodeToString(digest.Sum(nil))
			changed, err := relabelHEVC(f, digest)
			if changed {
				originalSum = before
			}
			return err
		}
	}
	m.prepared = func() error {
		_, err := l.writer.ExecContext(ctx, `UPDATE tgdl_ingest_files SET sha256=? WHERE path=?`, hex.EncodeToString(digest.Sum(nil)), filepath.ToSlash(relative))
		return err
	}
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return Record{}, err
	}
	defer root.Close()
	path, err := m.DownloadInRoot(ctx, item.Identity, root, relative)
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, cleanupErr := l.writer.ExecContext(cleanupCtx, `DELETE FROM tgdl_ingest_files WHERE path=?`, filepath.ToSlash(relative))
		return Record{}, errors.Join(err, cleanupErr)
	}
	f, info, err := l.open(relative)
	if err != nil {
		return Record{}, err
	}
	fingerprint, stampErr := fileFingerprint(f, info)
	f.Close()
	if stampErr != nil {
		return Record{}, stampErr
	}
	sum := hex.EncodeToString(digest.Sum(nil))
	contentRelease, err := l.enter(ctx, "sha256:"+sum)
	if err != nil {
		return Record{}, err
	}
	defer contentRelease()
	if record, found, err := l.existingByHash(ctx, item, sum, originalSum); err != nil {
		return Record{}, err
	} else if found {
		record.SkipReason = "sha256_match"
		if err := root.Remove(path); err != nil {
			return record, fmt.Errorf("remove redundant downloaded file: %w", err)
		}
		if _, err := l.writer.ExecContext(ctx, `DELETE FROM tgdl_ingest_files WHERE path=?`, filepath.ToSlash(path)); err != nil {
			return record, err
		}
		return record, nil
	}
	if record, found, err := l.reuseByHash(ctx, item, sum, originalSum); err != nil {
		return Record{}, err
	} else if found {
		record.SkipReason = "sha256_match"
		// No catalog entry has ever named our unique destination. Deleting
		// only this transfer's file cannot remove another message's media.
		if err := root.Remove(path); err != nil {
			return record, fmt.Errorf("remove redundant downloaded file: %w", err)
		}
		if _, err := l.writer.ExecContext(ctx, `DELETE FROM tgdl_ingest_files WHERE path=?`, filepath.ToSlash(path)); err != nil {
			return record, err
		}
		return record, nil
	}
	record, err := l.register(ctx, item, candidate{path: relative, sha256: sum, sourceSHA: originalSum, info: info, fingerprint: fingerprint}, false)
	// A failed catalog commit intentionally leaves the completed file in place
	// for recovery rather than claiming success or deleting downloaded data.
	if err != nil {
		return Record{}, fmt.Errorf("catalog registration failed for %s: %w", relative, err)
	}
	return record, nil
}

// existingByHash and reuseByHash match a catalog row by the published bytes
// or by Telegram's original bytes (source_hash), for each given hash: the
// download's own hash first, then its original when relabelling changed it.
func (l *Library) existingByHash(ctx context.Context, item Item, sums ...string) (Record, bool, error) {
	for _, sum := range sums {
		if sum == "" {
			continue
		}
		if record, found, err := l.existing(ctx, item, `d.file_hash=?`, sum); err != nil || found {
			return record, found, err
		}
		if record, found, err := l.existing(ctx, item, `d.source_hash=?`, sum); err != nil || found {
			return record, found, err
		}
	}
	return Record{}, false, nil
}

func (l *Library) reuseByHash(ctx context.Context, item Item, sums ...string) (Record, bool, error) {
	for _, sum := range sums {
		if sum == "" {
			continue
		}
		if record, found, err := l.reuse(ctx, item, `d.file_hash=? AND d.file_size=?`, sum, item.Identity.Size); err != nil || found {
			return record, found, err
		}
		if record, found, err := l.reuse(ctx, item, `d.source_hash=? AND d.file_size=?`, sum, item.Identity.Size); err != nil || found {
			return record, found, err
		}
	}
	return Record{}, false, nil
}

type hashClient struct {
	Client
	digest hash.Hash
}

func (c hashClient) Download(ctx context.Context, id telegram.MediaIdentity, w io.Writer) error {
	return c.Client.Download(ctx, id, io.MultiWriter(w, c.digest))
}

func safeComponent(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, value)
	value = strings.Trim(value, " .")
	for len(value) > 120 {
		_, n := utf8.DecodeLastRuneInString(value)
		value = value[:len(value)-n]
	}
	if value == "" {
		value = "media"
	}
	return value
}

// Folder layouts (#128).
const (
	LayoutChatType      = "chat_type"
	LayoutChatTopicType = "chat_topic_type"
	LayoutChatTypeTopic = "chat_type_topic"
)

// ValidLayout reports whether v names a folder layout.
func ValidLayout(v string) bool {
	return v == LayoutChatType || v == LayoutChatTopicType || v == LayoutChatTypeTopic
}

// TopicFolder names a topic's folder: its name with the ID as a suffix, so
// a renamed topic keeps one folder and two topics with one name never mix.
func TopicFolder(id int64, name string) string {
	suffix := " (" + strconv.FormatInt(id, 10) + ")"
	name = strings.TrimSpace(name)
	if name == "" {
		return "Topic" + suffix
	}
	name = safeComponent(name)
	for len(name)+len(suffix) > 120 {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	return strings.TrimRight(name, " .") + suffix
}

// GroupFolder names a chat's top folder: its name, or its ID while the
// name is unknown.
func GroupFolder(id, name string) string {
	if strings.TrimSpace(name) == "" {
		name = id
	}
	return safeComponent(name)
}

// reserve picks the file of a transfer and writes it into the journal.
func (l *Library) reserve(ctx context.Context, item Item) (string, error) {
	payload, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	l.naming.Lock()
	defer l.naming.Unlock()
	wanted, err := l.destination(item)
	if err != nil {
		return "", err
	}
	relative := wanted
	for n := 2; item.Template != ""; n++ {
		taken, err := l.Taken(ctx, relative)
		if err != nil {
			return "", err
		}
		if !taken {
			break
		}
		if n > mostSameName {
			item.Template = "" // the random letters are always free
			if relative, err = l.destination(item); err != nil {
				return "", err
			}
			break
		}
		relative = filepath.Join(filepath.Dir(wanted), Numbered(filepath.Base(wanted), n))
	}
	_, err = l.writer.ExecContext(ctx, `INSERT INTO tgdl_ingest_files(path,item,generation) VALUES(?,?,?)`, filepath.ToSlash(relative), string(payload), item.generation)
	return relative, err
}

const mostSameName = 1000

// Taken reports whether a name belongs to anything: a file on disk, one on
// its way, one the library lists though it is gone or in an archive, or one
// that is about to be deleted. Case is ignored, as many disks do.
func (l *Library) Taken(ctx context.Context, relative string) (bool, error) {
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for _, name := range []string{relative, filepath.Join(filepath.Dir(relative), partName(filepath.Base(relative)))} {
		if _, err := root.Lstat(name); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	path := filepath.ToSlash(relative)
	var taken bool
	err = l.reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tgdl_ingest_files WHERE path=?1 COLLATE NOCASE)
		OR EXISTS(SELECT 1 FROM tgdl_file_cleanup WHERE path=?1 COLLATE NOCASE)
		OR EXISTS(SELECT 1 FROM tgdl_trash WHERE stored=?1 COLLATE NOCASE)
		OR EXISTS(SELECT 1 FROM downloads WHERE file_path=?1) OR EXISTS(SELECT 1 FROM downloads WHERE archive_location IS NOT NULL AND archive_path=?1)`, path).Scan(&taken)
	return taken, err
}

func (l *Library) destination(item Item) (string, error) {
	folder := "documents"
	switch item.Type {
	case "photo":
		folder = "images"
	case "video":
		folder = "videos"
	case "audio":
		folder = "audio"
	case "sticker":
		folder = "stickers"
	case "gif":
		folder = "gifs"
	}
	group := GroupFolder(item.GroupID, item.GroupName)
	dir := filepath.Join(group, folder)
	if item.TopicID > 0 {
		topic := TopicFolder(item.TopicID, item.TopicName)
		// Reuse the topic's earlier folder unless that one was only named
		// "Topic (<id>)" because the name was unknown then.
		if existing := safeComponent(item.TopicFolder); item.TopicFolder != "" && strings.HasSuffix(existing, " ("+strconv.FormatInt(item.TopicID, 10)+")") &&
			(existing != TopicFolder(item.TopicID, "") || strings.TrimSpace(item.TopicName) == "") {
			topic = existing
		}
		switch item.Layout {
		case LayoutChatTopicType:
			dir = filepath.Join(group, topic, folder)
		case LayoutChatTypeTopic:
			dir = filepath.Join(group, folder, topic)
		}
	}
	file := ""
	if item.Template != "" {
		var folders []string
		folders, file = RenderName(item.Template, item)
		dir = filepath.Join(append([]string{dir}, folders...)...)
	}
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// No user-controlled directory symlink may be used by the transfer path.
	parts := strings.Split(dir, string(filepath.Separator))
	prefix := ""
	for _, part := range parts {
		prefix = filepath.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("media destination contains a symlink")
		}
	}
	if file != "" {
		return filepath.Join(dir, file), nil
	}
	name := safeComponent(item.Name)
	extension := filepath.Ext(name)
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	name = strings.TrimSuffix(name, extension) + "_" + strconv.FormatInt(item.MessageID, 10) + "_" + hex.EncodeToString(random) + extension
	return filepath.Join(dir, name), nil
}

type candidate struct {
	path, sha256, fingerprint string
	// sourceSHA is the hash of Telegram's bytes when the file was changed
	// on download; empty otherwise.
	sourceSHA string
	info      os.FileInfo
}

var ErrSuperseded = errors.New("Telegram message was superseded by a later ingestion")

var errCandidateChanged = errors.New("media candidate changed before registration")

func (l *Library) open(name string) (*os.File, os.FileInfo, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, nil, os.ErrPermission
	}
	f, err := os.OpenInRoot(l.root, name)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = os.ErrPermission
		}
		return nil, nil, err
	}
	return f, info, nil
}

func sameMedia(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// existing finds, when item.SkipDuplicates is set, an entry of another
// message whose media matches `where` and whose file is still on disk. A
// message that already has its own entry is never skipped: that is a repair
// or an edit, and it goes through the normal path.
func (l *Library) existing(ctx context.Context, item Item, where string, args ...any) (Record, bool, error) {
	if !item.SkipDuplicates {
		return Record{}, false, nil
	}
	var own bool
	if err := l.reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM downloads WHERE group_id=? AND message_id=?)`, item.GroupID, item.MessageID).Scan(&own); err != nil || own {
		return Record{}, false, err
	}
	rows, err := l.reader.QueryContext(ctx, `SELECT d.id,d.file_path,COALESCE(d.file_hash,'') FROM downloads d
		WHERE d.status='completed' AND d.file_path IS NOT NULL AND d.file_path<>'' AND (`+where+`) ORDER BY d.id LIMIT 20`, args...)
	if err != nil {
		return Record{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var path, sum string
		if err := rows.Scan(&id, &path, &sum); err != nil {
			return Record{}, false, err
		}
		f, info, err := l.open(path)
		if err != nil {
			continue
		}
		f.Close()
		if info.Size() <= 0 {
			continue
		}
		return Record{ID: id, Path: filepath.ToSlash(path), SHA256: sum, Reused: true, Skipped: true}, true, nil
	}
	return Record{}, false, rows.Err()
}

func (l *Library) reuse(ctx context.Context, item Item, where string, args ...any) (Record, bool, error) {
	// The identity index eliminates filename scans. A verified size/mtime hash
	// cache avoids rereading multi-gigabyte media for every forwarded message.
	rows, err := l.reader.QueryContext(ctx, `WITH candidates AS (
        SELECT DISTINCT d.file_path FROM downloads d
        WHERE d.status='completed' AND d.file_path IS NOT NULL AND (`+where+`)
    ) SELECT d.file_path,NULL,v.size,v.mtime_ns,v.sha256,v.fingerprint,
        (SELECT min(lower(o.file_hash)) FROM downloads o WHERE o.file_path=d.file_path AND o.file_hash<>''),
        (SELECT max(lower(o.file_hash)) FROM downloads o WHERE o.file_path=d.file_path AND o.file_hash<>'')
        FROM candidates d LEFT JOIN tgdl_verified_media v ON v.path=d.file_path`, args...)
	if err != nil {
		return Record{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var storedHash, cachedHash, cachedFingerprint, minHash, maxHash sql.NullString
		var size, mtime sql.NullInt64
		if err := rows.Scan(&path, &storedHash, &size, &mtime, &cachedHash, &cachedFingerprint, &minHash, &maxHash); err != nil {
			return Record{}, false, err
		}
		f, info, err := l.open(path)
		if err != nil {
			// Unreadable, non-regular and root-escaping historical entries are
			// never dedup evidence. Another valid candidate can still win.
			continue
		}
		if info.Size() != item.Identity.Size {
			f.Close()
			continue
		}
		fingerprint, err := fileFingerprint(f, info)
		if err != nil {
			f.Close()
			return Record{}, false, err
		}
		sum := cachedHash.String
		if fingerprint == "" || fingerprint != cachedFingerprint.String || !cachedHash.Valid || !size.Valid || !mtime.Valid || size.Int64 != info.Size() || mtime.Int64 != info.ModTime().UnixNano() {
			h := sha256.New()
			buf := make([]byte, 1<<20)
			for {
				if err = ctx.Err(); err != nil {
					break
				}
				var n int
				n, err = f.Read(buf)
				if n > 0 {
					_, _ = h.Write(buf[:n])
				}
				if err != nil {
					break
				}
			}
			if err != nil && err != io.EOF {
				f.Close()
				return Record{}, false, err
			}
			after, err := f.Stat()
			if err != nil {
				f.Close()
				return Record{}, false, err
			}
			afterStamp, stampErr := fileFingerprint(f, after)
			if stampErr != nil {
				f.Close()
				return Record{}, false, stampErr
			}
			if !sameMedia(info, after) || fingerprint != afterStamp {
				f.Close()
				continue
			}
			sum = hex.EncodeToString(h.Sum(nil))
		}
		f.Close()
		if (storedHash.Valid && storedHash.String != "" && !strings.EqualFold(storedHash.String, sum)) || (cachedHash.Valid && cachedHash.String != "" && !strings.EqualFold(cachedHash.String, sum)) {
			continue
		}
		if (minHash.Valid && minHash.String != sum) || (maxHash.Valid && maxHash.String != sum) {
			continue
		}
		record, err := l.register(ctx, item, candidate{path: path, sha256: sum, info: info, fingerprint: fingerprint}, true)
		if errors.Is(err, errCandidateChanged) {
			continue
		}
		return record, err == nil, err
	}
	return Record{}, false, rows.Err()
}

func (l *Library) register(ctx context.Context, item Item, media candidate, reused bool) (Record, error) {
	tx, err := l.writer.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, err
	}
	defer tx.Rollback()
	// Acquire the write lock before inspecting disk: the deletion outbox uses
	// this same lock, so a retained path cannot be unlinked before commit.
	if _, err := tx.ExecContext(ctx, `UPDATE tgdl_file_cleanup SET path=path WHERE 0`); err != nil {
		return Record{}, err
	}
	var generation int64
	if err := tx.QueryRowContext(ctx, `SELECT generation FROM tgdl_message_generations WHERE group_id=? AND message_id=?`, item.GroupID, item.MessageID).Scan(&generation); err != nil {
		return Record{}, err
	}
	if generation != item.generation {
		return Record{}, ErrSuperseded
	}
	f, info, err := l.open(media.path)
	if err != nil {
		if os.IsNotExist(err) {
			return Record{}, errCandidateChanged
		}
		return Record{}, err
	}
	fingerprint, stampErr := fileFingerprint(f, info)
	f.Close()
	if stampErr != nil {
		return Record{}, stampErr
	}
	if !sameMedia(media.info, info) || (media.fingerprint != "" && media.fingerprint != fingerprint) {
		return Record{}, errCandidateChanged
	}
	var previousPath, previousHash sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT file_path,file_hash FROM downloads WHERE group_id=? AND message_id=?`, item.GroupID, item.MessageID).Scan(&previousPath, &previousHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Record{}, err
	}
	inserted := errors.Is(err, sql.ErrNoRows)
	var id int64
	facts := item.Facts
	var reactions, views, counted any
	if item.Post.Date > 0 {
		reactions, views, counted = item.Post.Reactions, item.Post.Views, time.Now().Unix()
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO downloads(group_id,group_name,message_id,file_name,file_size,file_type,file_path,file_hash,source_hash,telegram_media_kind,telegram_media_id,telegram_media_size,
		telegram_mime,media_width,media_height,media_duration_ms,forward_origin,telegram_thumb,ttl_seconds,topic_id,topic_name,posted_at,album_id,caption,caption_id,reactions,views,counted_at,status)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'completed') ON CONFLICT(group_id,message_id) DO UPDATE SET
		group_name=excluded.group_name,file_name=excluded.file_name,file_size=excluded.file_size,file_type=excluded.file_type,
		file_path=excluded.file_path,file_hash=excluded.file_hash,source_hash=excluded.source_hash,telegram_media_kind=excluded.telegram_media_kind,
		telegram_media_id=excluded.telegram_media_id,telegram_media_size=excluded.telegram_media_size,
		telegram_mime=excluded.telegram_mime,media_width=excluded.media_width,media_height=excluded.media_height,
		media_duration_ms=excluded.media_duration_ms,forward_origin=excluded.forward_origin,telegram_thumb=excluded.telegram_thumb,
		ttl_seconds=COALESCE(excluded.ttl_seconds,ttl_seconds),topic_id=COALESCE(excluded.topic_id,topic_id),topic_name=COALESCE(excluded.topic_name,topic_name),
		posted_at=COALESCE(excluded.posted_at,posted_at),album_id=COALESCE(excluded.album_id,album_id),
		caption=COALESCE(excluded.caption,caption),caption_id=COALESCE(excluded.caption_id,caption_id),
		reactions=COALESCE(excluded.reactions,reactions),views=COALESCE(excluded.views,views),counted_at=COALESCE(excluded.counted_at,counted_at),status='completed' RETURNING id`,
		item.GroupID, item.GroupName, item.MessageID, item.Name, item.Identity.Size, item.Type, filepath.ToSlash(media.path), media.sha256, nullString(media.sourceSHA), item.Identity.Kind, item.Identity.ID, item.Identity.Size,
		nullString(facts.Mime), nullInt(int64(facts.Width)), nullInt(int64(facts.Height)), nullInt(facts.DurationMs), nullString(facts.Origin), nullBytes(facts.Thumb), nullInt(int64(item.TTLSeconds)), nullInt(item.TopicID), nullString(item.TopicName),
		nullInt(int64(item.Post.Date)), nullNonZero(item.Post.AlbumID), nullString(item.Post.Caption), nullInt(item.Post.CaptionID), reactions, views, counted).Scan(&id)
	if err != nil {
		return Record{}, err
	}
	if err := ShareAlbumCaption(ctx, tx, item.GroupID, item.Post.AlbumID); err != nil {
		return Record{}, err
	}
	// A source-delete receipt can arrive before or during the byte transfer.
	// Apply its state in the same transaction as catalog publication/recovery.
	if _, err := tx.ExecContext(ctx, `UPDATE downloads SET
      pending_until=CASE WHEN rescued_at IS NOT NULL OR (SELECT rescued_at FROM tgdl_rescue_messages WHERE group_id=? AND message_id=?) IS NOT NULL THEN NULL
        WHEN ? THEN (SELECT pending_until FROM tgdl_rescue_messages WHERE group_id=? AND message_id=?) ELSE pending_until END,
      rescued_at=COALESCE(rescued_at,(SELECT rescued_at FROM tgdl_rescue_messages WHERE group_id=? AND message_id=?))
      WHERE id=? AND EXISTS(SELECT 1 FROM tgdl_rescue_messages WHERE group_id=? AND message_id=?)`,
		item.GroupID, item.MessageID, inserted, item.GroupID, item.MessageID, item.GroupID, item.MessageID, id, item.GroupID, item.MessageID); err != nil {
		return Record{}, err
	}
	if previousPath.Valid && (!previousHash.Valid || !strings.EqualFold(previousHash.String, media.sha256)) {
		if err := l.InvalidateDerived(ctx, tx, id); err != nil {
			return Record{}, err
		}
	}
	if previousPath.Valid && previousPath.String != "" && previousPath.String != media.path {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_file_cleanup(path) VALUES(?)`, previousPath.String); err != nil {
			return Record{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tgdl_verified_media(path,size,mtime_ns,sha256,fingerprint) VALUES(?,?,?,?,?) ON CONFLICT(path) DO UPDATE SET size=excluded.size,mtime_ns=excluded.mtime_ns,sha256=excluded.sha256,fingerprint=excluded.fingerprint`, filepath.ToSlash(media.path), info.Size(), info.ModTime().UnixNano(), media.sha256, fingerprint); err != nil {
		return Record{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_ingest_files WHERE path=?`, filepath.ToSlash(media.path)); err != nil {
		return Record{}, err
	}
	if err := tx.Commit(); err != nil {
		return Record{}, err
	}
	return Record{ID: id, Path: filepath.ToSlash(media.path), SHA256: media.sha256, Reused: reused}, l.CleanDerived(ctx)
}

// ShareAlbumCaption gives the album's files without words those of its first
// file that has some.
func ShareAlbumCaption(ctx context.Context, tx *sql.Tx, groupID string, albumID int64) error {
	if albumID == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE downloads SET caption=s.caption, caption_id=s.caption_id
		FROM (SELECT caption, caption_id FROM downloads WHERE group_id=? AND album_id=? AND caption_id IS NOT NULL ORDER BY caption_id LIMIT 1) s
		WHERE downloads.group_id=? AND downloads.album_id=? AND downloads.caption_id IS NULL`, groupID, albumID, groupID, albumID)
	return err
}

// Album IDs may be negative.
func nullNonZero(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// Unknown facts stay NULL so "not reported" never matches as zero.
func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullInt(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}

func nullBytes(v []byte) any {
	if len(v) == 0 {
		return nil
	}
	return v
}

// ImportPath is where an imported file (#129) is placed under the downloads
// folder: the same chat and type folders as a download, keeping the file's
// own name.
func ImportPath(groupName, groupID, fileType, fileName string) string {
	group := groupName
	if strings.TrimSpace(group) == "" {
		group = groupID
	}
	folder := "documents"
	switch fileType {
	case "photo":
		folder = "images"
	case "video":
		folder = "videos"
	case "audio":
		folder = "audio"
	case "sticker":
		folder = "stickers"
	case "gif":
		folder = "gifs"
	}
	return safeComponent(group) + "/" + folder + "/" + safeComponent(fileName)
}
