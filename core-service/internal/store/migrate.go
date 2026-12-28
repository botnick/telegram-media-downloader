// Package store owns the single Go SQLite writer and the read pool.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/botnick/telegram-media-downloader/core-service/internal/sqliteuri"
)

//go:embed schema.sql engine_schema.sql
var schemaFS embed.FS

const schemaVersion = 1

// SchemaVersion is the database schema this build writes. A full backup
// records it, and restore refuses a backup from a newer schema.
func SchemaVersion() int { return schemaVersion }

// DB contains the writer and read-only query pool used by the Go server.
type DB struct {
	Writer *sql.DB
	Reader *sql.DB
}

// Open creates the database at dataDir/db.sqlite and applies migrations.
func Open(ctx context.Context, dataDir string) (*DB, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("data directory is required")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	dbPath := filepath.Join(dataDir, "db.sqlite")
	writer, err := sql.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	if err := configure(ctx, writer); err != nil {
		writer.Close()
		return nil, err
	}
	if _, err := RunMigrations(ctx, writer); err != nil {
		writer.Close()
		return nil, err
	}
	reader, err := sql.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		writer.Close()
		return nil, fmt.Errorf("open reader: %w", err)
	}
	reader.SetMaxOpenConns(8)
	reader.SetMaxIdleConns(8)
	if err := configure(ctx, reader); err != nil {
		reader.Close()
		writer.Close()
		return nil, err
	}
	return &DB{Writer: writer, Reader: reader}, nil
}

// PRAGMAs belong to each connection, including new pool entries and replacement
// connections after cancellation. Configuring just the first connection leaves
// subsequent readers/writers without the intended busy timeout or constraints.
func sqliteDSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	return sqliteuri.File(path, q)
}

func configure(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`)
	if err != nil {
		return fmt.Errorf("configure sqlite: %w", err)
	}
	return nil
}

// RunMigrations is idempotent and safe for a database created by the existing
// Node release. It never drops or renames an existing column.
func RunMigrations(ctx context.Context, db *sql.DB) (int, error) {
	if db == nil {
		return 0, errors.New("nil sqlite database")
	}
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='downloads'`).Scan(&tables); err != nil {
		return 0, fmt.Errorf("inspect schema: %w", err)
	}
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return 0, fmt.Errorf("read embedded schema: %w", err)
	}
	if tables != 0 {
		// Databases created by older Node releases lack columns and tables
		// that later releases added lazily (or never). Add what is missing
		// before the base schema creates indexes that reference them.
		if err := reconcileSchema(ctx, db, string(schema)); err != nil {
			return 0, fmt.Errorf("upgrade older database schema: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, makeIdempotent(string(schema))); err != nil {
		return 0, fmt.Errorf("apply base schema: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_schema_meta (version INTEGER NOT NULL); INSERT INTO tgdl_schema_meta(version) SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM tgdl_schema_meta);`); err != nil {
		return 0, fmt.Errorf("record schema version: %w", err)
	}
	// File cleanup is a durable outbox: a process exit between the database
	// commit and unlink must not silently abandon files or undo deleted rows.
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_file_cleanup (path TEXT PRIMARY KEY NOT NULL)`); err != nil {
		return 0, fmt.Errorf("create file cleanup queue: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_verified_media (
		path TEXT PRIMARY KEY NOT NULL, size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL, sha256 TEXT NOT NULL, fingerprint TEXT NOT NULL
	)`); err != nil {
		return 0, fmt.Errorf("create verified media cache: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_ingest_files (
        path TEXT PRIMARY KEY NOT NULL, item TEXT NOT NULL, generation INTEGER NOT NULL, sha256 TEXT NOT NULL DEFAULT ''
    )`); err != nil {
		return 0, fmt.Errorf("create ingest journal: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_processing_attempts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, group_id TEXT NOT NULL, group_name TEXT NOT NULL DEFAULT '', message_id INTEGER NOT NULL,
		file_name TEXT NOT NULL DEFAULT '', file_size INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT '',
		outcome TEXT NOT NULL DEFAULT 'processing', reason TEXT NOT NULL DEFAULT '', media_hash TEXT NOT NULL DEFAULT '', media_key TEXT NOT NULL DEFAULT '',
		forward_status TEXT NOT NULL DEFAULT 'not_applicable', forward_reason TEXT NOT NULL DEFAULT '',
		local_delete_status TEXT NOT NULL DEFAULT 'not_requested', local_delete_reason TEXT NOT NULL DEFAULT '', local_deleted INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL, completed_at INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return 0, fmt.Errorf("create processing history: %w", err)
	}
	// When the file was saved: completed_at also waits for the forward.
	var downloadedColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_processing_attempts') WHERE name='downloaded_at'`).Scan(&downloadedColumn); err != nil {
		return 0, err
	}
	if downloadedColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_processing_attempts ADD COLUMN downloaded_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, fmt.Errorf("add processing history download time: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_processing_attempts_group_id ON tgdl_processing_attempts(group_id,id DESC)`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_processing_attempts_message ON tgdl_processing_attempts(group_id,message_id,id DESC)`); err != nil {
		return 0, err
	}
	// The startup recovery below only touches unfinished attempts; these
	// partial indexes keep it from scanning the whole history on every boot.
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_processing_attempts_open ON tgdl_processing_attempts(id) WHERE outcome='processing';
		CREATE INDEX IF NOT EXISTS idx_tgdl_processing_attempts_forward_open ON tgdl_processing_attempts(forward_status) WHERE forward_status IN ('pending','processing')`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_forward_queue (
		id INTEGER PRIMARY KEY AUTOINCREMENT, history_id INTEGER NOT NULL DEFAULT 0, group_id TEXT NOT NULL, group_name TEXT NOT NULL DEFAULT '',
		message_id INTEGER NOT NULL, file_name TEXT NOT NULL DEFAULT '', topic_id INTEGER NOT NULL DEFAULT 0, caption TEXT NOT NULL DEFAULT '',
		record_id INTEGER NOT NULL DEFAULT 0, file_path TEXT NOT NULL DEFAULT '', facts_json TEXT NOT NULL DEFAULT '{}', source_message BLOB NOT NULL DEFAULT X'', forward_config_json TEXT NOT NULL DEFAULT '{}', status TEXT NOT NULL DEFAULT 'pending',
		reason TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, completed_at INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return 0, fmt.Errorf("create forward queue: %w", err)
	}
	columns, err := db.QueryContext(ctx, `PRAGMA table_info(tgdl_forward_queue)`)
	if err != nil {
		return 0, err
	}
	hasForwardConfig := false
	hasForwardStage, hasForwardDestinations, hasForwardAttempts, hasForwardRetryAt, hasForwardSourceKind, hasSourceMessage := false, false, false, false, false, false
	for columns.Next() {
		var cid, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err := columns.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			columns.Close()
			return 0, err
		}
		if name == "forward_config_json" {
			hasForwardConfig = true
		}
		if name == "stage" {
			hasForwardStage = true
		}
		if name == "destinations_json" {
			hasForwardDestinations = true
		}
		if name == "attempts" {
			hasForwardAttempts = true
		}
		if name == "retry_at" {
			hasForwardRetryAt = true
		}
		if name == "source_kind" {
			hasForwardSourceKind = true
		}
		if name == "source_message" {
			hasSourceMessage = true
		}
	}
	if err := columns.Close(); err != nil {
		return 0, err
	}
	if !hasForwardConfig {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN forward_config_json TEXT NOT NULL DEFAULT '{}'`); err != nil {
			return 0, fmt.Errorf("add forward queue config snapshot: %w", err)
		}
	}
	if !hasForwardStage {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN stage TEXT NOT NULL DEFAULT 'forward'`); err != nil {
			return 0, err
		}
	}
	if !hasForwardDestinations {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN destinations_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return 0, err
		}
	}
	if !hasForwardAttempts {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, err
		}
	}
	if !hasForwardRetryAt {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN retry_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, err
		}
	}
	if !hasForwardSourceKind {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN source_kind TEXT NOT NULL DEFAULT ''`); err != nil {
			return 0, fmt.Errorf("add forward queue source kind: %w", err)
		}
	}
	if !hasSourceMessage {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_forward_queue ADD COLUMN source_message BLOB NOT NULL DEFAULT X''`); err != nil {
			return 0, fmt.Errorf("add forward queue source message: %w", err)
		}
	}
	// Only once, when the column arrives: later rows set source_kind on insert.
	if !hasForwardSourceKind {
		if _, err := db.ExecContext(ctx, `UPDATE tgdl_forward_queue SET source_kind='scan_direct'
			WHERE id IN (
				SELECT MIN(id) FROM tgdl_forward_queue
				WHERE history_id=0 AND record_id=0 AND file_path=''
				GROUP BY group_id,message_id
			)
			AND NOT EXISTS (
				SELECT 1 FROM tgdl_forward_queue existing
				WHERE existing.group_id=tgdl_forward_queue.group_id AND existing.message_id=tgdl_forward_queue.message_id AND existing.source_kind='scan_direct'
			)`); err != nil {
			return 0, fmt.Errorf("backfill direct scan deduplication keys: %w", err)
		}
	}
	// Early builds of the forward queue keyed the scan dedupe index on the
	// stage; rebuild it only when that older definition is still present.
	var scanOnceSQL sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_tgdl_forward_scan_once'`).Scan(&scanOnceSQL); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if scanOnceSQL.Valid && !strings.Contains(scanOnceSQL.String, "source_kind") {
		if _, err := db.ExecContext(ctx, `DROP INDEX idx_tgdl_forward_scan_once`); err != nil {
			return 0, err
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_forward_queue_state (id INTEGER PRIMARY KEY CHECK(id=1), paused INTEGER NOT NULL DEFAULT 0);
		INSERT INTO tgdl_forward_queue_state(id,paused) VALUES(1,0) ON CONFLICT(id) DO NOTHING;
		CREATE TABLE IF NOT EXISTS tgdl_forward_queue_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, job_id INTEGER NOT NULL, action TEXT NOT NULL, created_at INTEGER NOT NULL, detail TEXT NOT NULL DEFAULT '');
		CREATE TABLE IF NOT EXISTS tgdl_forward_account_limits (account_id TEXT PRIMARY KEY NOT NULL, blocked_until INTEGER NOT NULL DEFAULT 0);
		CREATE TABLE IF NOT EXISTS tgdl_topic_mirror (source_group TEXT NOT NULL, source_topic INTEGER NOT NULL, dest_group TEXT NOT NULL, dest_topic INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, PRIMARY KEY(source_group,source_topic,dest_group));
		CREATE UNIQUE INDEX IF NOT EXISTS idx_tgdl_forward_scan_once ON tgdl_forward_queue(group_id,message_id) WHERE source_kind='scan_direct';
		CREATE INDEX IF NOT EXISTS idx_tgdl_forward_queue_message ON tgdl_forward_queue(group_id,message_id);
		CREATE INDEX IF NOT EXISTS idx_tgdl_forward_queue_history ON tgdl_forward_queue(history_id) WHERE history_id<>0;`); err != nil {
		return 0, fmt.Errorf("create independent forward queue state: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_forward_queue_status ON tgdl_forward_queue(status,id)`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_forward_queue_due ON tgdl_forward_queue(status,retry_at,id)`); err != nil {
		return 0, err
	}
	// Match the actionable Queue UI's priority expression and id DESC ordering.
	// A plain (status,id) index cannot satisfy ORDER BY CASE(status).
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_forward_queue_page ON tgdl_forward_queue(
		(CASE status WHEN 'pending' THEN 0 WHEN 'processing' THEN 1 WHEN 'uncertain' THEN 2 ELSE 3 END), id DESC
	) WHERE status IN ('pending','processing','failed','interrupted','uncertain')`); err != nil {
		return 0, fmt.Errorf("create forward queue pagination index: %w", err)
	}
	now := time.Now().UnixMilli()
	// Only a destination that was being sent can have reached Telegram; a job
	// stopped before that (pacing, FloodWait gate, fallback download) is safe
	// to run again.
	if _, err := db.ExecContext(ctx, `UPDATE tgdl_forward_queue SET status='uncertain',reason='server restarted while Telegram delivery outcome was unknown',updated_at=?,completed_at=? WHERE status='processing' AND instr(destinations_json,'"status":"processing"')>0`, now, now); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE tgdl_forward_queue SET status='pending',reason='server restarted before forwarding completed',retry_at=0,updated_at=? WHERE status='processing'`, now); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET outcome='interrupted',reason='server restarted before processing completed',completed_at=? WHERE outcome='processing'`, now); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET forward_status='uncertain',forward_reason='server restarted while Telegram delivery outcome was unknown',completed_at=?
		WHERE forward_status<>'uncertain' AND id IN (SELECT history_id FROM tgdl_forward_queue WHERE status='uncertain' AND history_id<>0)`, now); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE tgdl_processing_attempts SET forward_status='interrupted',forward_reason='server restarted before forwarding completed',completed_at=?
		WHERE forward_status IN ('pending','processing') AND ((forward_status='processing' AND NOT EXISTS (SELECT 1 FROM tgdl_forward_queue q WHERE q.history_id=tgdl_processing_attempts.id AND q.status='uncertain'))
		OR (forward_status='pending' AND NOT EXISTS (SELECT 1 FROM tgdl_forward_queue q WHERE q.history_id=tgdl_processing_attempts.id AND q.status IN ('pending','processing','uncertain'))))`, now); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_derived_cleanup (area TEXT NOT NULL,path TEXT NOT NULL,PRIMARY KEY(area,path))`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_message_generations (
      group_id TEXT NOT NULL,message_id INTEGER NOT NULL,generation INTEGER NOT NULL,PRIMARY KEY(group_id,message_id))`); err != nil {
		return 0, err
	}
	engineSchema, err := schemaFS.ReadFile("engine_schema.sql")
	if err != nil {
		return 0, err
	}
	if _, err = db.ExecContext(ctx, string(engineSchema)); err != nil {
		return 0, fmt.Errorf("create engine schema: %w", err)
	}
	var pausedColumn int
	var originColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_work') WHERE name='origin'`).Scan(&originColumn); err != nil {
		return 0, err
	}
	if originColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_work ADD COLUMN origin TEXT NOT NULL DEFAULT 'live'`); err != nil {
			return 0, err
		}
	}
	// Self-destructing media jumps the queue; the claim order (and so this
	// index) gained a TTL lane. Rebuild an index from older releases once.
	var ttlColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_work') WHERE name='ttl_seconds'`).Scan(&ttlColumn); err != nil {
		return 0, err
	}
	if ttlColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_work ADD COLUMN ttl_seconds INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, err
		}
	}
	// Dashboard job priorities (#140) add two lanes to the claim order.
	var priorityColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_work') WHERE name='priority'`).Scan(&priorityColumn); err != nil {
		return 0, err
	}
	if priorityColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_work ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, err
		}
	}
	var prioritySQL sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_tgdl_work_priority'`).Scan(&prioritySQL); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if prioritySQL.Valid && (!strings.Contains(prioritySQL.String, "ttl_seconds") || !strings.Contains(prioritySQL.String, "priority>0")) {
		if _, err := db.ExecContext(ctx, `DROP INDEX idx_tgdl_work_priority`); err != nil {
			return 0, err
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_tgdl_work_priority ON tgdl_work(status,paused,CASE WHEN ttl_seconds>0 THEN 0 WHEN priority>0 THEN 1 WHEN priority<0 THEN 4 WHEN origin='history' THEN 3 ELSE 2 END,id)`); err != nil {
		return 0, err
	}
	var refreshColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_work') WHERE name='refresh_required'`).Scan(&refreshColumn); err != nil {
		return 0, err
	}
	if refreshColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_work ADD COLUMN refresh_required INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, err
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('tgdl_work') WHERE name='paused'`).Scan(&pausedColumn); err != nil {
		return 0, fmt.Errorf("inspect queue schema: %w", err)
	}
	if pausedColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_work ADD COLUMN paused INTEGER NOT NULL DEFAULT 0`); err != nil {
			return 0, fmt.Errorf("add queue pause state: %w", err)
		}
	}
	// Descriptive Telegram media facts for likely-duplicate detection. Added
	// columns only; existing rows simply keep NULLs.
	for _, column := range []struct{ name, kind string }{
		{"telegram_mime", "TEXT"}, {"media_width", "INTEGER"}, {"media_height", "INTEGER"},
		{"media_duration_ms", "INTEGER"}, {"forward_origin", "TEXT"}, {"telegram_thumb", "BLOB"},
		// SHA-256 of Telegram's original bytes when the published file was
		// changed on download (HEVC hev1 relabelled to hvc1); NULL otherwise.
		{"source_hash", "TEXT"},
	} {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('downloads') WHERE name=?`, column.name).Scan(&exists); err != nil {
			return 0, err
		}
		if exists == 0 {
			if _, err := db.ExecContext(ctx, `ALTER TABLE downloads ADD COLUMN `+column.name+` `+column.kind); err != nil {
				return 0, fmt.Errorf("add media fact %s: %w", column.name, err)
			}
		}
	}
	// Archive locations: an archived entry keeps its catalog row with
	// file_path NULL and remembers where the file went. Added columns only;
	// older versions read the database unchanged.
	for _, column := range []struct{ name, kind string }{
		{"archive_location", "TEXT"}, {"archive_path", "TEXT"}, {"archived_at", "INTEGER"},
	} {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('downloads') WHERE name=?`, column.name).Scan(&exists); err != nil {
			return 0, err
		}
		if exists == 0 {
			if _, err := db.ExecContext(ctx, `ALTER TABLE downloads ADD COLUMN `+column.name+` `+column.kind); err != nil {
				return 0, fmt.Errorf("add archive column %s: %w", column.name, err)
			}
		}
	}
	// Forum topics (#128): the topic a file came from, and its name when it
	// was downloaded.
	for _, column := range []struct{ name, kind string }{
		{"topic_id", "INTEGER"}, {"topic_name", "TEXT"},
	} {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('downloads') WHERE name=?`, column.name).Scan(&exists); err != nil {
			return 0, err
		}
		if exists == 0 {
			if _, err := db.ExecContext(ctx, `ALTER TABLE downloads ADD COLUMN `+column.name+` `+column.kind); err != nil {
				return 0, fmt.Errorf("add topic column %s: %w", column.name, err)
			}
		}
	}
	// The Telegram post a file came from: when it was posted (unix seconds; 0
	// when Telegram no longer has it), its album, and its words. An album has
	// its words on one message, so every file of it carries them, with
	// caption_id saying whose they are.
	for _, column := range []struct{ name, kind string }{
		{"posted_at", "INTEGER"}, {"album_id", "INTEGER"}, {"caption", "TEXT"}, {"caption_id", "INTEGER"},
		// How the post was received, and when that was read; the files of an
		// album all carry the most liked message's number.
		{"reactions", "INTEGER"}, {"views", "INTEGER"}, {"counted_at", "INTEGER"},
	} {
		var exists int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('downloads') WHERE name=?`, column.name).Scan(&exists); err != nil {
			return 0, err
		}
		if exists == 0 {
			if _, err := db.ExecContext(ctx, `ALTER TABLE downloads ADD COLUMN `+column.name+` `+column.kind); err != nil {
				return 0, fmt.Errorf("add post column %s: %w", column.name, err)
			}
		}
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_downloads_undated ON downloads(group_id, message_id) WHERE posted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_downloads_uncounted ON downloads(group_id, message_id) WHERE (counted_at IS NULL OR counted_at<posted_at+172800)`,
		`CREATE INDEX IF NOT EXISTS idx_liked ON downloads(reactions, views, id)`,
		`CREATE INDEX IF NOT EXISTS idx_liked_group ON downloads(group_id, reactions, views, id)`,
		`CREATE INDEX IF NOT EXISTS idx_downloads_album ON downloads(group_id, album_id) WHERE album_id IS NOT NULL`,
		// Sorting by the post's time; see postedOrder in the app package.
		`CREATE INDEX IF NOT EXISTS idx_posted ON downloads(` + postedOrder + `, message_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_posted_pinned ON downloads(pinned, ` + postedOrder + `, message_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_posted_type ON downloads(file_type, ` + postedOrder + `, message_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_posted_group ON downloads(group_id, ` + postedOrder + `, message_id, id)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS tgdl_captions_fts USING fts5(caption, content='downloads', content_rowid='id', tokenize='trigram')`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_captions_ai AFTER INSERT ON downloads WHEN new.caption<>'' BEGIN
			INSERT INTO tgdl_captions_fts(rowid, caption) VALUES (new.id, new.caption);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_captions_ad AFTER DELETE ON downloads WHEN old.caption<>'' BEGIN
			INSERT INTO tgdl_captions_fts(tgdl_captions_fts, rowid, caption) VALUES ('delete', old.id, old.caption);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_captions_before BEFORE UPDATE OF caption ON downloads WHEN old.caption<>'' BEGIN
			INSERT INTO tgdl_captions_fts(tgdl_captions_fts, rowid, caption) VALUES ('delete', old.id, old.caption);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_captions_after AFTER UPDATE OF caption ON downloads WHEN new.caption<>'' BEGIN
			INSERT INTO tgdl_captions_fts(rowid, caption) VALUES (new.id, new.caption);
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("post facts schema: %w", err)
		}
	}
	// Look-alikes: what a picture or video shows, as internal/looks stores it
	// (NULL when it has nothing to compare), and the pairs a person told apart.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_looks (
			download_id INTEGER PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
			prints BLOB, width INTEGER, height INTEGER, duration_ms INTEGER)`,
		`CREATE TABLE IF NOT EXISTS tgdl_looks_apart (
			a INTEGER NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			b INTEGER NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			PRIMARY KEY(a, b)) WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_looks_apart_b ON tgdl_looks_apart(b)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("look-alike schema: %w", err)
		}
	}
	// What photos and videos show, one row per file, as internal/sight packs it.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_sights (
			download_id INTEGER PRIMARY KEY NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			status TEXT NOT NULL, moments BLOB, model TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_sights_status ON tgdl_sights(status, updated_at)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("sight schema: %w", err)
		}
	}
	// How far each video or long recording was played (Continue watching).
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_watch (
		download_id INTEGER PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
		position_ms INTEGER NOT NULL, duration_ms INTEGER NOT NULL,
		done INTEGER NOT NULL DEFAULT 0, hidden INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL)`); err != nil {
		return 0, fmt.Errorf("watch schema: %w", err)
	}
	// What audio files say about themselves, read when they are played.
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_music (
		download_id INTEGER PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE,
		title TEXT NOT NULL, artist TEXT NOT NULL, album TEXT NOT NULL,
		duration_ms INTEGER NOT NULL, lyrics TEXT NOT NULL)`); err != nil {
		return 0, fmt.Errorf("music schema: %w", err)
	}
	// Albums; one with a search (JSON) finds its files by itself.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_albums (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL COLLATE NOCASE UNIQUE,
			search TEXT, created_at INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tgdl_album_files (
			album_id INTEGER NOT NULL REFERENCES tgdl_albums(id) ON DELETE CASCADE,
			download_id INTEGER NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			added_at INTEGER NOT NULL, PRIMARY KEY(album_id, download_id)) WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_album_files_download ON tgdl_album_files(download_id)`,
		// Links that open a whole album. Without live, only what was in it
		// when the link was made: by added_at, or up to last_id for a search.
		`CREATE TABLE IF NOT EXISTS tgdl_album_shares (
			id INTEGER PRIMARY KEY AUTOINCREMENT, album_id INTEGER NOT NULL REFERENCES tgdl_albums(id) ON DELETE CASCADE,
			created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL, revoked_at INTEGER, label TEXT, password TEXT,
			live INTEGER NOT NULL, last_id INTEGER NOT NULL, access_count INTEGER NOT NULL DEFAULT 0, last_accessed_at INTEGER)`,
		`CREATE INDEX IF NOT EXISTS idx_album_shares_album ON tgdl_album_shares(album_id)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("albums schema: %w", err)
		}
	}
	// What happens by itself with files that match, and which files each
	// automation has handled.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_automations (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, enabled INTEGER NOT NULL, spec TEXT NOT NULL,
			since INTEGER NOT NULL, created_at INTEGER NOT NULL,
			handled INTEGER NOT NULL DEFAULT 0, last_at INTEGER NOT NULL DEFAULT 0, problem TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS tgdl_automation_files (
			automation_id INTEGER NOT NULL REFERENCES tgdl_automations(id) ON DELETE CASCADE,
			download_id INTEGER NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			trashed INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(automation_id, download_id)) WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS idx_automation_files_download ON tgdl_automation_files(download_id)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("automations schema: %w", err)
		}
	}
	// Messages of the last hours, kept for good once they are deleted on
	// Telegram (deleted_at). account_id is '' for channels and supergroups.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_unsent (
			id INTEGER PRIMARY KEY AUTOINCREMENT, account_id TEXT NOT NULL, group_id TEXT NOT NULL, channel_id INTEGER NOT NULL, message_id INTEGER NOT NULL,
			kind TEXT NOT NULL, chat_name TEXT, sender_id TEXT, sender_name TEXT, date INTEGER NOT NULL, kept_at INTEGER NOT NULL, deleted_at INTEGER,
			text TEXT NOT NULL, before TEXT, entities TEXT, media_kind TEXT, media_name TEXT, mime TEXT, size INTEGER NOT NULL, seconds INTEGER NOT NULL, file TEXT,
			UNIQUE(account_id, group_id, message_id))`,
		`CREATE INDEX IF NOT EXISTS idx_unsent_message ON tgdl_unsent(channel_id, message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_unsent_waiting ON tgdl_unsent(kept_at) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_unsent_deleted ON tgdl_unsent(deleted_at, id) WHERE deleted_at IS NOT NULL`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("unsent messages schema: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_downloads_topic ON downloads(group_id, topic_id, id) WHERE topic_id IS NOT NULL`); err != nil {
		return 0, err
	}
	// Message archive (#126): every message of chats with archiveMessages
	// on, kept after Telegram deletes it. Trigram full-text search works for
	// any script, Thai and Chinese included.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_chat_messages (
			group_id TEXT NOT NULL, message_id INTEGER NOT NULL, account_id TEXT NOT NULL DEFAULT '', channel_id INTEGER NOT NULL DEFAULT 0,
			date INTEGER NOT NULL DEFAULT 0, edit_date INTEGER, sender_id TEXT, sender_name TEXT, post_author TEXT,
			text TEXT NOT NULL DEFAULT '', entities TEXT, reply_to INTEGER, topic_id INTEGER, forward TEXT, grouped_id INTEGER,
			service TEXT, media_kind TEXT, media_name TEXT, deleted_at INTEGER, archived_at INTEGER NOT NULL,
			PRIMARY KEY(group_id, message_id))`,
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_date ON tgdl_chat_messages(group_id, date, message_id)`,
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_delete ON tgdl_chat_messages(channel_id, message_id)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS tgdl_chat_messages_fts USING fts5(text, sender_name, content='tgdl_chat_messages', tokenize='trigram')`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_chat_messages_ai AFTER INSERT ON tgdl_chat_messages BEGIN
			INSERT INTO tgdl_chat_messages_fts(rowid, text, sender_name) VALUES (new.rowid, new.text, COALESCE(new.sender_name,''));
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_chat_messages_ad AFTER DELETE ON tgdl_chat_messages BEGIN
			INSERT INTO tgdl_chat_messages_fts(tgdl_chat_messages_fts, rowid, text, sender_name) VALUES ('delete', old.rowid, old.text, COALESCE(old.sender_name,''));
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_chat_messages_au AFTER UPDATE OF text, sender_name ON tgdl_chat_messages BEGIN
			INSERT INTO tgdl_chat_messages_fts(tgdl_chat_messages_fts, rowid, text, sender_name) VALUES ('delete', old.rowid, old.text, COALESCE(old.sender_name,''));
			INSERT INTO tgdl_chat_messages_fts(rowid, text, sender_name) VALUES (new.rowid, new.text, COALESCE(new.sender_name,''));
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("message archive schema: %w", err)
		}
	}
	// Earlier texts of edited messages. date is when a text was written, both
	// in unix seconds. Bots that edit one message for days keep the original
	// and the latest 49.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_message_edits (
			id INTEGER PRIMARY KEY AUTOINCREMENT, group_id TEXT NOT NULL, message_id INTEGER NOT NULL,
			date INTEGER NOT NULL, replaced_at INTEGER NOT NULL, text TEXT NOT NULL, entities TEXT)`,
		`CREATE INDEX IF NOT EXISTS idx_message_edits ON tgdl_message_edits(group_id, message_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_deleted ON tgdl_chat_messages(deleted_at) WHERE deleted_at IS NOT NULL`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_message_edits_keep AFTER UPDATE OF text ON tgdl_chat_messages WHEN old.text<>new.text AND old.text<>'' BEGIN
			INSERT INTO tgdl_message_edits(group_id, message_id, date, replaced_at, text, entities)
				VALUES (old.group_id, old.message_id, COALESCE(old.edit_date, old.date), COALESCE(new.edit_date, CAST(strftime('%s','now') AS INTEGER)), old.text, old.entities);
			DELETE FROM tgdl_message_edits WHERE group_id=old.group_id AND message_id=old.message_id
				AND id>(SELECT MIN(id) FROM tgdl_message_edits WHERE group_id=old.group_id AND message_id=old.message_id)
				AND id<=(SELECT id FROM tgdl_message_edits WHERE group_id=old.group_id AND message_id=old.message_id ORDER BY id DESC LIMIT 1 OFFSET 49);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_message_edits_drop AFTER DELETE ON tgdl_chat_messages BEGIN
			DELETE FROM tgdl_message_edits WHERE group_id=old.group_id AND message_id=old.message_id;
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("message edits schema: %w", err)
		}
	}
	// Translated messages, and captions with the group 'file' and the ID of the
	// file. source is a hash of the text it was made from; an empty text means
	// that one is in the language already.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_translations (
			group_id TEXT NOT NULL, message_id INTEGER NOT NULL, lang TEXT NOT NULL, source TEXT NOT NULL,
			text TEXT NOT NULL, model TEXT NOT NULL, created_at INTEGER NOT NULL,
			PRIMARY KEY(group_id, message_id, lang)) WITHOUT ROWID`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_translations_message AFTER DELETE ON tgdl_chat_messages BEGIN
			DELETE FROM tgdl_translations WHERE group_id=old.group_id AND message_id=old.message_id;
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_translations_file AFTER DELETE ON downloads BEGIN
			DELETE FROM tgdl_translations WHERE group_id='file' AND message_id=old.id;
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("translations schema: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS archive_locations (
		id TEXT PRIMARY KEY, name TEXT NOT NULL, path TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL)`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_downloads_archive ON downloads(archive_location) WHERE archive_location IS NOT NULL`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_source_hash ON downloads(source_hash) WHERE source_hash IS NOT NULL`); err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_media_facts ON downloads(file_type, media_duration_ms, media_width, media_height) WHERE media_width IS NOT NULL OR media_duration_ms IS NOT NULL`); err != nil {
		return 0, err
	}
	// Unseen badges (#148): per chat, how far the dashboard has looked.
	// media_seen_id is a downloads.id cursor, messages_seen_at an
	// archived_at (unix ms) cursor; both only move forward. The row with
	// group_id '' is the baseline for chats without a row of their own.
	// It is written once, at the current end of the library, so an
	// upgrade starts with no badges instead of flagging every old file.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_chat_seen (
			group_id TEXT PRIMARY KEY NOT NULL, media_seen_id INTEGER NOT NULL DEFAULT 0,
			messages_seen_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0)`,
		`INSERT OR IGNORE INTO tgdl_chat_seen(group_id, media_seen_id, messages_seen_at, updated_at) VALUES ('',
			(SELECT COALESCE(MAX(id),0) FROM downloads),
			MAX((SELECT COALESCE(MAX(archived_at),0) FROM tgdl_chat_messages), CAST(strftime('%s','now') AS INTEGER)*1000),
			CAST(strftime('%s','now') AS INTEGER)*1000)`,
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_archived ON tgdl_chat_messages(archived_at)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("unseen badge schema: %w", err)
		}
	}
	// How far somebody has read in the conversation itself (#159): everything
	// up to the message read_message (see readingOrder in app/unseen_api.go)
	// that was here at read_at, and files up to read_media.
	for _, column := range []string{"read_message", "read_at", "read_media"} {
		if _, err := db.ExecContext(ctx, `ALTER TABLE tgdl_chat_seen ADD COLUMN `+column+` INTEGER`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return 0, fmt.Errorf("unseen badge schema: %w", err)
		}
	}
	// Whether a file of another server is at its archive location, and the way
	// to find a message among all of its files.
	if _, err := db.ExecContext(ctx, `ALTER TABLE peer_downloads ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return 0, fmt.Errorf("peer catalog schema: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_peer_downloads_message ON peer_downloads(group_id, message_id)`); err != nil {
		return 0, fmt.Errorf("peer catalog schema: %w", err)
	}
	// Archiving by itself (app/archive_rules.go): what was moved when, and the
	// files somebody brought back, which stay.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_archive_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, location TEXT NOT NULL,
			started_at INTEGER NOT NULL, finished_at INTEGER NOT NULL, files INTEGER NOT NULL, bytes INTEGER NOT NULL,
			skipped INTEGER NOT NULL, failed INTEGER NOT NULL, error TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS tgdl_archive_keep (download_id INTEGER PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("archive rules schema: %w", err)
		}
	}
	// Files written beside the videos for Jellyfin and Kodi (app/info_files.go).
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tgdl_info_files (
		location TEXT NOT NULL, path TEXT NOT NULL, signature TEXT NOT NULL, PRIMARY KEY(location, path)) WITHOUT ROWID`); err != nil {
		return 0, fmt.Errorf("info files schema: %w", err)
	}
	// Transcripts: what is said in a video or a voice message, one row per
	// file. segments is [{s,e,t}] in milliseconds; text is all of it, for the
	// same trigram search the messages have.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_transcripts (
			download_id INTEGER PRIMARY KEY NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			status TEXT NOT NULL, date INTEGER NOT NULL DEFAULT 0, text TEXT NOT NULL DEFAULT '', segments TEXT NOT NULL DEFAULT '[]',
			language TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_transcripts_status ON tgdl_transcripts(status, updated_at)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS tgdl_transcripts_fts USING fts5(text, content='tgdl_transcripts', content_rowid='download_id', tokenize='trigram')`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_transcripts_ai AFTER INSERT ON tgdl_transcripts BEGIN
			INSERT INTO tgdl_transcripts_fts(rowid, text) VALUES (new.download_id, new.text);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_transcripts_ad AFTER DELETE ON tgdl_transcripts BEGIN
			INSERT INTO tgdl_transcripts_fts(tgdl_transcripts_fts, rowid, text) VALUES ('delete', old.download_id, old.text);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_transcripts_au AFTER UPDATE OF text ON tgdl_transcripts BEGIN
			INSERT INTO tgdl_transcripts_fts(tgdl_transcripts_fts, rowid, text) VALUES ('delete', old.download_id, old.text);
			INSERT INTO tgdl_transcripts_fts(rowid, text) VALUES (new.download_id, new.text);
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("transcript schema: %w", err)
		}
	}
	// Text in pictures and videos, one row per file. lines is [{t,b}] with the
	// corners in thousandths of the picture, or [{t,s,e}] in milliseconds;
	// text is all of it, and folded the same as a search compares it.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_picture_texts (
			download_id INTEGER PRIMARY KEY NOT NULL REFERENCES downloads(id) ON DELETE CASCADE,
			status TEXT NOT NULL, date INTEGER NOT NULL DEFAULT 0, text TEXT NOT NULL DEFAULT '', folded TEXT NOT NULL DEFAULT '',
			lines TEXT NOT NULL DEFAULT '[]', model TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_picture_texts_status ON tgdl_picture_texts(status, updated_at)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS tgdl_picture_texts_fts USING fts5(text, folded, content='tgdl_picture_texts', content_rowid='download_id', tokenize='trigram')`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_picture_texts_ai AFTER INSERT ON tgdl_picture_texts BEGIN
			INSERT INTO tgdl_picture_texts_fts(rowid, text, folded) VALUES (new.download_id, new.text, new.folded);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_picture_texts_ad AFTER DELETE ON tgdl_picture_texts BEGIN
			INSERT INTO tgdl_picture_texts_fts(tgdl_picture_texts_fts, rowid, text, folded) VALUES ('delete', old.download_id, old.text, old.folded);
		END`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_picture_texts_au AFTER UPDATE OF text, folded ON tgdl_picture_texts BEGIN
			INSERT INTO tgdl_picture_texts_fts(tgdl_picture_texts_fts, rowid, text, folded) VALUES ('delete', old.download_id, old.text, old.folded);
			INSERT INTO tgdl_picture_texts_fts(rowid, text, folded) VALUES (new.download_id, new.text, new.folded);
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("picture text schema: %w", err)
		}
	}
	// When the post of a file was deleted on Telegram (unix ms), as far as an
	// older database knows: from the message archive and rescue mode.
	var goneColumn int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('downloads') WHERE name='gone_at'`).Scan(&goneColumn); err != nil {
		return 0, err
	}
	if goneColumn == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE downloads ADD COLUMN gone_at INTEGER`); err != nil {
			return 0, fmt.Errorf("add deletion time: %w", err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE downloads SET gone_at=rescued_at WHERE rescued_at IS NOT NULL;
			UPDATE downloads SET gone_at=m.deleted_at FROM (SELECT group_id,message_id,deleted_at FROM tgdl_chat_messages WHERE deleted_at IS NOT NULL) m
			WHERE gone_at IS NULL AND downloads.group_id=m.group_id AND downloads.message_id=m.message_id`); err != nil {
			return 0, fmt.Errorf("fill deletion times: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_downloads_gone ON downloads(gone_at) WHERE gone_at IS NOT NULL`); err != nil {
		return 0, err
	}
	// The trash: deleted downloads with all that belonged to them (data), for a
	// number of days. stored is where the file is now, path where it was; an id
	// is never used twice, so a restored entry gets its own back. A file that
	// another entry still uses stays in place and may be renamed with it.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_trash (
			id INTEGER PRIMARY KEY, batch TEXT NOT NULL DEFAULT '', group_id TEXT NOT NULL, group_name TEXT, message_id INTEGER NOT NULL,
			file_name TEXT, file_type TEXT, file_size INTEGER, path TEXT, stored TEXT, deleted_at INTEGER NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_trash_deleted ON tgdl_trash(deleted_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_trash_batch ON tgdl_trash(batch)`,
		`CREATE INDEX IF NOT EXISTS idx_trash_stored ON tgdl_trash(stored)`,
		`CREATE TRIGGER IF NOT EXISTS tgdl_trash_follow AFTER UPDATE OF file_path ON downloads
			WHEN old.file_path<>'' AND new.file_path<>'' AND new.file_path<>old.file_path AND new.file_hash IS old.file_hash BEGIN
			UPDATE tgdl_trash SET stored=REPLACE(new.file_path,char(92),'/') WHERE stored=REPLACE(old.file_path,char(92),'/');
		END`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("trash schema: %w", err)
		}
	}
	// People who see chosen chats only, and where they are signed in.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS tgdl_people (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, code TEXT NOT NULL UNIQUE, chats TEXT NOT NULL, download INTEGER NOT NULL DEFAULT 1,
			until INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, last_seen INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS tgdl_person_sessions (token TEXT PRIMARY KEY, person_id INTEGER NOT NULL, issued_at INTEGER NOT NULL, expires_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_person_sessions ON tgdl_person_sessions(person_id)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return 0, fmt.Errorf("people schema: %w", err)
		}
	}
	var version int
	// The old runtime placed stories in the message ID namespace. Relocate
	// only positively identified story rows; keep row IDs, files and metadata.
	// A conflicting reserved key is an error, never permission to overwrite.
	if _, err := db.ExecContext(ctx, `UPDATE downloads SET message_id=4294967296+message_id WHERE file_type='stories' AND message_id BETWEEN 1 AND 2147483647`); err != nil {
		return 0, fmt.Errorf("separate story catalog identifiers: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT version FROM tgdl_schema_meta LIMIT 1`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// postedOrder is a file's post time, or its download time while that is
// unknown. Queries must use the same expression to use the indexes.
const postedOrder = `COALESCE(NULLIF(posted_at,0), CAST(strftime('%s', created_at) AS INTEGER))`

func makeIdempotent(schema string) string {
	schema = strings.ReplaceAll(schema, "CREATE VIRTUAL TABLE ", "CREATE VIRTUAL TABLE IF NOT EXISTS ")
	schema = strings.ReplaceAll(schema, "CREATE TABLE ", "CREATE TABLE IF NOT EXISTS ")
	schema = strings.ReplaceAll(schema, "CREATE INDEX ", "CREATE INDEX IF NOT EXISTS ")
	schema = strings.ReplaceAll(schema, "CREATE TRIGGER ", "CREATE TRIGGER IF NOT EXISTS ")
	return schema
}

// reconcileSchema adds every column of the reference schema that an existing
// table lacks. Columns are only ever added, never changed or dropped; a
// primary-key column cannot be added and is left alone.
func reconcileSchema(ctx context.Context, db *sql.DB, schema string) error {
	ref, err := sql.Open("sqlite", "file:tgdl-schema-reference?mode=memory&cache=private")
	if err != nil {
		return err
	}
	defer ref.Close()
	ref.SetMaxOpenConns(1)
	if _, err := ref.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("load reference schema: %w", err)
	}
	rows, err := ref.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND sql NOT LIKE 'CREATE VIRTUAL%'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	type column struct {
		name, kind string
		notNull    bool
		dflt       sql.NullString
		pk         int
	}
	read := func(conn *sql.DB, table string) ([]column, error) {
		rows, err := conn.QueryContext(ctx, `SELECT name,type,"notnull",dflt_value,pk FROM pragma_table_info(?)`, table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []column
		for rows.Next() {
			var c column
			if err := rows.Scan(&c.name, &c.kind, &c.notNull, &c.dflt, &c.pk); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, rows.Err()
	}
	for _, table := range tables {
		have, err := read(db, table)
		if err != nil {
			return err
		}
		if len(have) == 0 {
			continue // missing table: the idempotent base schema creates it
		}
		existing := map[string]bool{}
		for _, c := range have {
			existing[strings.ToLower(c.name)] = true
		}
		want, err := read(ref, table)
		if err != nil {
			return err
		}
		for _, c := range want {
			if existing[strings.ToLower(c.name)] || c.pk > 0 {
				continue
			}
			stmt := `ALTER TABLE "` + table + `" ADD COLUMN "` + c.name + `" ` + c.kind
			if c.dflt.Valid {
				if c.notNull {
					stmt += " NOT NULL"
				}
				stmt += " DEFAULT " + c.dflt.String
			}
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("add %s.%s: %w", table, c.name, err)
			}
		}
	}
	return nil
}
