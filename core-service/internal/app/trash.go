package app

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
)

// The trash keeps what a person deleted for a number of days. The file moves
// to .trash inside the downloads folder and its catalog row, with everything
// that belongs to it (albums, texts, faces, share links), into tgdl_trash; no
// query of the library has to know about it. What the program removes by
// itself (disk rotation, rescue, missing files) does not come here.

const (
	trashDir         = ".trash"
	trashDefaultDays = 30
	trashMaxDays     = 3650
	trashChunk       = 200
	trashEvery       = time.Hour
)

// trashDays is how long deleted files stay; 0 turns the trash off.
func (a *App) trashDays(ctx context.Context) int {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return trashDefaultDays
	}
	set, _ := cfg["trash"].(map[string]any)
	days := number(set["days"], trashDefaultDays)
	if days < 0 || days > trashMaxDays {
		return trashDefaultDays
	}
	return int(days)
}

func validateTrash(value any) string {
	const msg = "trash.days must be an integer from 0 to 3650"
	set, ok := value.(map[string]any)
	if !ok {
		return msg
	}
	if raw, there := set["days"]; there {
		days, ok := raw.(float64)
		if !ok || days < 0 || days > trashMaxDays || days != float64(int(days)) {
			return msg
		}
	}
	return ""
}

// newTrashBatch names one deletion, so that Undo brings back all of it. It is
// empty while the trash is off.
func (a *App) newTrashBatch(ctx context.Context) string {
	if a.trashDays(ctx) == 0 {
		return ""
	}
	id, err := randomID()
	if err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return id
}

// trashRecord is a deleted row and the rows of other tables that belonged to
// it. Values are SQL literals, which hold every type SQLite has.
type trashRecord struct {
	Row  map[string]string `json:"row"`
	Side []trashSide       `json:"side,omitempty"`
}

type trashSide struct {
	Table string            `json:"t"`
	Row   map[string]string `json:"r"`
}

type trashLink struct{ table, column string }

// trashLinks finds the tables whose rows go when a download goes. The backup
// queue is left out: it queues a restored file by itself.
func trashLinks(ctx context.Context, tx *sql.Tx) ([]trashLink, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name,f."from" FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f
		WHERE m.type='table' AND f."table"='downloads' AND f.on_delete='CASCADE' AND m.name<>'backup_jobs' ORDER BY m.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []trashLink
	for rows.Next() {
		var l trashLink
		if err := rows.Scan(&l.table, &l.column); err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

func sqlName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func tableColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	return queryPaths(ctx, tx, `SELECT name FROM pragma_table_info('`+strings.ReplaceAll(table, `'`, `''`)+`')`)
}

// trashReader reads rows as literals and remembers each table's columns.
type trashReader struct {
	tx      *sql.Tx
	columns map[string][]string
}

func (t *trashReader) rows(ctx context.Context, table, where string, args ...any) ([]map[string]string, error) {
	columns := t.columns[table]
	if columns == nil {
		var err error
		if columns, err = tableColumns(ctx, t.tx, table); err != nil {
			return nil, err
		}
		t.columns[table] = columns
	}
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = "quote(" + sqlName(c) + ")"
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT `+strings.Join(quoted, ",")+` FROM `+sqlName(table)+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		values := make([]string, len(columns))
		into := make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		row := make(map[string]string, len(columns))
		for i, c := range columns {
			if values[i] != "NULL" {
				row[c] = values[i]
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// literal turns what quote() wrote back into a value.
func literal(s string) (any, error) {
	switch {
	case s == "" || s == "NULL":
		return nil, nil
	case s[0] == '\'' && len(s) >= 2:
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	case s[0] == 'X' && len(s) >= 3:
		return hex.DecodeString(s[2 : len(s)-1])
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	return strconv.ParseFloat(s, 64)
}

func literalText(s string) string {
	v, _ := literal(s)
	text, _ := v.(string)
	return text
}

// insertRow puts a kept row back; columns this version lacks are left out.
func (t *trashReader) insertRow(ctx context.Context, verb, table string, row map[string]string) error {
	columns := t.columns[table]
	if columns == nil {
		var err error
		if columns, err = tableColumns(ctx, t.tx, table); err != nil {
			return err
		}
		t.columns[table] = columns
	}
	var names, marks []string
	var args []any
	for _, c := range columns {
		raw, there := row[c]
		if !there {
			continue
		}
		value, err := literal(raw)
		if err != nil {
			return err
		}
		names, marks, args = append(names, sqlName(c)), append(marks, "?"), append(args, value)
	}
	if len(names) == 0 {
		return nil
	}
	_, err := t.tx.ExecContext(ctx, verb+` INTO `+sqlName(table)+`(`+strings.Join(names, ",")+`) VALUES(`+strings.Join(marks, ",")+`)`, args...)
	return err
}

// trashRows moves the matching rows into the trash inside the caller's
// transaction. Their files are moved after it committed (moveToTrash).
func (a *App) trashRows(ctx context.Context, tx *sql.Tx, batch, where string, args ...any) ([]int64, error) {
	ids, err := trashIDs(ctx, tx, `SELECT id FROM downloads WHERE `+where, args...)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	links, err := trashLinks(ctx, tx)
	if err != nil {
		return nil, err
	}
	reader := &trashReader{tx: tx, columns: map[string][]string{}}
	now := time.Now().UnixMilli()
	for _, id := range ids {
		found, err := reader.rows(ctx, "downloads", "id=?", id)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		record := trashRecord{Row: found[0]}
		people := map[string]bool{}
		for _, link := range links {
			side, err := reader.rows(ctx, link.table, sqlName(link.column)+"=?", id)
			if err != nil {
				return nil, err
			}
			for _, row := range side {
				// A person goes with their last face, so keep them too.
				if person := row["person_id"]; link.table == "faces" && person != "" && !people[person] {
					people[person] = true
					who, err := reader.rows(ctx, "people", "id="+person)
					if err != nil {
						return nil, err
					}
					for _, p := range who {
						record.Side = append(record.Side, trashSide{"people", p})
					}
				}
				record.Side = append(record.Side, trashSide{link.table, row})
			}
		}
		data, err := json.Marshal(record)
		if err != nil {
			return nil, err
		}
		// A path outside the downloads folder is never touched.
		var stored any
		if name, err := mediaName(literalText(record.Row["file_path"])); err == nil {
			stored = filepath.ToSlash(name)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO tgdl_trash(id,batch,group_id,group_name,message_id,file_name,file_type,file_size,path,stored,deleted_at,data)
			SELECT id,?,group_id,group_name,message_id,file_name,file_type,file_size,?,?,?,? FROM downloads WHERE id=?`, batch, stored, stored, now, string(data), id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM downloads WHERE id=?`, id); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func trashIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func inTrash(stored string) bool { return strings.HasPrefix(stored, trashDir+"/") }

const notInTrashDir = `stored IS NOT NULL AND stored NOT LIKE '.trash/%'`

// moveToTrash moves files whose row is in the trash out of the chat folders.
// A file another entry still uses stays, and so does one that cannot be moved
// (open on Windows, a folder on another disk); the hourly pass tries again.
func (a *App) moveToTrash(ctx context.Context) error {
	after := int64(0)
	for {
		last, err := a.moveSomeToTrash(ctx, after)
		if err != nil || last == 0 {
			return err
		}
		after = last
	}
}

func (a *App) moveSomeToTrash(ctx context.Context, after int64) (int64, error) {
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Take the writer lock first: nothing may begin to use a file meanwhile.
	if _, err = tx.ExecContext(ctx, `UPDATE tgdl_trash SET id=id WHERE 0`); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,stored FROM tgdl_trash WHERE id>? AND `+notInTrashDir+` ORDER BY id LIMIT ?`, after, trashChunk)
	if err != nil {
		return 0, err
	}
	type entry struct {
		id     int64
		stored string
	}
	var entries []entry
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.id, &e.stored); err != nil {
			break
		}
		entries = append(entries, e)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil || len(entries) == 0 {
		return 0, err
	}
	root, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	defer root.Close()
	used, err := a.usedFiles(ctx, tx)
	if err != nil {
		return 0, err
	}
	moved := map[string]string{} // a file deleted together with a twin entry
	for _, e := range entries {
		after = e.id
		key := used.key(e.stored)
		if used.files[key] {
			continue
		}
		to, twin := moved[key]
		if !twin {
			to = trashDir + "/" + strconv.FormatInt(e.id, 10) + "/" + filepath.Base(filepath.FromSlash(e.stored))
		}
		if _, err := root.Lstat(filepath.FromSlash(to)); err != nil {
			info, err := root.Lstat(filepath.FromSlash(e.stored))
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if err := root.MkdirAll(filepath.Dir(filepath.FromSlash(to)), 0o700); err != nil {
				continue
			}
			if err := root.Rename(filepath.FromSlash(e.stored), filepath.FromSlash(to)); err != nil {
				_ = root.Remove(filepath.Dir(filepath.FromSlash(to)))
				continue
			}
		}
		moved[key] = to
		if _, err := tx.ExecContext(ctx, `UPDATE tgdl_trash SET stored=? WHERE stored=?`, to, e.stored); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_verified_media WHERE REPLACE(path,char(92),'/')=?`, e.stored); err != nil {
			return 0, err
		}
	}
	return after, tx.Commit()
}

// usedFiles is every file the library lists. Old and imported entries may
// write a path in another way (backslashes, ./, a linked folder).
type usedFiles struct {
	root    string
	folders map[string]string
	files   map[string]bool
}

func (a *App) usedFiles(ctx context.Context, tx *sql.Tx) (*usedFiles, error) {
	u := &usedFiles{root: a.downloadsDir, folders: map[string]string{}, files: map[string]bool{}}
	rows, err := tx.QueryContext(ctx, `SELECT file_path FROM downloads WHERE file_path<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		u.files[u.key(path)] = true
	}
	return u, rows.Err()
}

func (u *usedFiles) key(path string) string {
	name, err := mediaName(path)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(name)
	real, known := u.folders[dir]
	if !known {
		if real, err = filepath.EvalSymlinks(filepath.Join(u.root, dir)); err != nil {
			real = filepath.Join(u.root, dir)
		}
		u.folders[dir] = real
	}
	return filepath.Join(real, filepath.Base(name))
}

type trashRestored struct {
	Restored int `json:"restored"`
	Missing  int `json:"missing"` // the file is gone from the disk
	Blocked  int `json:"blocked"` // the library has another file from that post
}

var (
	errTrashMissing = errors.New("the file is no longer on the disk")
	errTrashBlocked = errors.New("the library has another file from this post")
)

func (a *App) restoreTrash(ctx context.Context, ids []int64) (trashRestored, error) {
	var out trashRestored
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(ctx); err != nil {
		return out, err
	}
	for _, id := range ids {
		switch err := a.restoreTrashed(ctx, id); {
		case err == nil:
			out.Restored++
		case errors.Is(err, sql.ErrNoRows): // restored or emptied meanwhile
		case errors.Is(err, errTrashMissing):
			out.Missing++
		case errors.Is(err, errTrashBlocked):
			out.Blocked++
		default:
			return out, err
		}
	}
	return out, a.library.CleanDerived(ctx)
}

func (a *App) restoreTrashed(ctx context.Context, id int64) error {
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE tgdl_trash SET id=id WHERE 0`); err != nil {
		return err
	}
	var data string
	var path, stored sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT data,path,stored FROM tgdl_trash WHERE id=?`, id).Scan(&data, &path, &stored); err != nil {
		return err
	}
	var record trashRecord
	if err = json.Unmarshal([]byte(data), &record); err != nil {
		return fmt.Errorf("read trash entry %d: %w", id, err)
	}
	reader := &trashReader{tx: tx, columns: map[string][]string{}}
	if same, err := a.restoreOnto(ctx, tx, record); err != nil || same {
		if err != nil {
			return err
		}
		// The post was downloaded again: its albums and pin went to that one.
		files, err := a.dropTrash(ctx, tx, "id=?", id)
		if err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return a.removeTrashFiles(ctx, files)
	}
	back := func() {}
	if stored.Valid {
		at, undo, err := a.placeRestored(ctx, tx, record, path.String, stored.String)
		if err != nil {
			return err
		}
		back = undo
		record.Row["file_path"] = "'" + strings.ReplaceAll(at, "'", "''") + "'"
		if at != stored.String {
			if _, err = tx.ExecContext(ctx, `UPDATE tgdl_trash SET stored=? WHERE stored=?`, at, stored.String); err != nil {
				back()
				return err
			}
		}
	}
	finish := func() error {
		if err := reader.insertRow(ctx, "INSERT", "downloads", record.Row); err != nil {
			return err
		}
		for _, side := range record.Side {
			// What it belonged to may be gone (an album, a face group).
			if err := reader.insertRow(ctx, "INSERT OR IGNORE", side.Table, side.Row); err != nil && !strings.Contains(err.Error(), "constraint") && !strings.Contains(err.Error(), "no such table") {
				return err
			}
		}
		// Bringing a file back also takes it off the list of files to refuse.
		for _, column := range []string{"file_hash", "source_hash"} {
			if hash := literalText(record.Row[column]); hash != "" {
				if _, err := tx.ExecContext(ctx, `DELETE FROM nsfw_hash_blocklist WHERE lower(file_hash)=lower(?)`, hash); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_trash WHERE id=?`, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := finish(); err != nil {
		back()
		return err
	}
	return nil
}

// restoreOnto handles a post that is in the library again: the same file
// takes over the albums and the pin, a different one keeps its place.
func (a *App) restoreOnto(ctx context.Context, tx *sql.Tx, record trashRecord) (bool, error) {
	group, _ := literal(record.Row["group_id"])
	message, _ := literal(record.Row["message_id"])
	var id int64
	var size sql.NullInt64
	var hash sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT id,file_size,file_hash FROM downloads WHERE group_id=? AND message_id=?`, group, message).Scan(&id, &size, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	was, _ := literal(record.Row["file_size"])
	wasHash := literalText(record.Row["file_hash"])
	if wasHash != "" && hash.String != "" && !strings.EqualFold(wasHash, hash.String) || (wasHash == "" || hash.String == "") && was != any(size.Int64) {
		return false, errTrashBlocked
	}
	for _, side := range record.Side {
		if side.Table != "tgdl_album_files" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_album_files(album_id,download_id,added_at) SELECT id,?,`+side.Row["added_at"]+` FROM tgdl_albums WHERE id=`+side.Row["album_id"], id); err != nil {
			return false, err
		}
	}
	if record.Row["pinned"] == "1" {
		if _, err := tx.ExecContext(ctx, `UPDATE downloads SET pinned=1 WHERE id=?`, id); err != nil {
			return false, err
		}
	}
	return true, nil
}

// placeRestored moves a file back where it was, or beside it when the name is
// taken by now. undo puts it back into the trash.
func (a *App) placeRestored(ctx context.Context, tx *sql.Tx, record trashRecord, path, stored string) (string, func(), error) {
	none := func() {}
	root, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		return "", none, err
	}
	there := func(name string) bool {
		info, err := root.Lstat(filepath.FromSlash(name))
		return err == nil && info.Mode().IsRegular()
	}
	defer root.Close()
	if !inTrash(stored) {
		if !there(stored) {
			return "", none, errTrashMissing
		}
		return stored, none, nil
	}
	used := func(name string) (used bool, err error) {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM downloads WHERE file_path=?1 COLLATE NOCASE)
			OR EXISTS(SELECT 1 FROM tgdl_ingest_files WHERE path=?1 COLLATE NOCASE) OR EXISTS(SELECT 1 FROM tgdl_file_cleanup WHERE path=?1 COLLATE NOCASE)
			OR EXISTS(SELECT 1 FROM tgdl_trash WHERE stored=?1 COLLATE NOCASE)`, name).Scan(&used)
		return used, err
	}
	if !there(stored) {
		// The server stopped between moving the file back and saving that.
		if busy, err := used(path); err != nil || busy || !there(path) {
			return "", none, errors.Join(errTrashMissing, err)
		}
		return path, none, nil
	}
	dir, name := filepath.ToSlash(filepath.Dir(filepath.FromSlash(path))), filepath.Base(filepath.FromSlash(path))
	if _, err := root.Lstat(filepath.FromSlash(dir)); err != nil {
		// The chat's folder has another name now: go where its files are.
		group, _ := literal(record.Row["group_id"])
		kind, _ := literal(record.Row["file_type"])
		var near string
		if tx.QueryRowContext(ctx, `SELECT file_path FROM downloads WHERE group_id=? AND file_type IS ? AND file_path<>'' ORDER BY id DESC LIMIT 1`, group, kind).Scan(&near) == nil {
			if near, err := mediaName(near); err == nil && !inTrash(filepath.ToSlash(near)) {
				dir = filepath.ToSlash(filepath.Dir(near))
			}
		}
	}
	if err := root.MkdirAll(filepath.FromSlash(dir), 0o700); err != nil {
		return "", none, err
	}
	to := name
	for n := 2; ; n++ {
		full := strings.TrimPrefix(dir+"/"+to, "./")
		_, statErr := root.Lstat(filepath.FromSlash(full))
		busy, err := used(full)
		if err != nil {
			return "", none, err
		}
		if !busy && errors.Is(statErr, os.ErrNotExist) {
			if err := root.Rename(filepath.FromSlash(stored), filepath.FromSlash(full)); err != nil {
				return "", none, fmt.Errorf("move the file back: %w", err)
			}
			undo := func() {
				_ = os.Rename(filepath.Join(a.downloadsDir, filepath.FromSlash(full)), filepath.Join(a.downloadsDir, filepath.FromSlash(stored)))
			}
			return full, undo, nil
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return "", none, statErr
		}
		if n > 10000 {
			return "", none, errors.New("no free name for the restored file")
		}
		to = download.Numbered(name, n)
	}
}

// dropTrash ends the matching entries inside the caller's transaction and
// journals their files and cached pictures for removal.
func (a *App) dropTrash(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,stored,data FROM tgdl_trash WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	type entry struct {
		id           int64
		stored       sql.NullString
		sprite, meta string
	}
	var entries []entry
	for rows.Next() {
		var e entry
		var data string
		if err = rows.Scan(&e.id, &e.stored, &data); err != nil {
			break
		}
		var record trashRecord
		if json.Unmarshal([]byte(data), &record) == nil {
			for _, side := range record.Side {
				if side.Table == "seekbar_sprites" {
					e.sprite, e.meta = literalText(side.Row["sprite_path"]), literalText(side.Row["meta_path"])
				}
			}
		}
		entries = append(entries, e)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if err := a.library.QueueDerived(ctx, tx, e.id, e.sprite, e.meta); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_trash WHERE id=?`, e.id); err != nil {
			return nil, err
		}
		if !e.stored.Valid {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_file_cleanup(path) VALUES(?)`, e.stored.String); err != nil {
			return nil, err
		}
		files = append(files, e.stored.String)
	}
	return files, nil
}

// removeTrashFiles removes journaled files. Nothing else can use a file in
// .trash, so those need no comparison with the whole library.
func (a *App) removeTrashFiles(ctx context.Context, files []string) error {
	outside := false
	var failures []error
	if len(files) > 0 {
		root, err := os.OpenRoot(a.downloadsDir)
		if err != nil {
			return err
		}
		defer root.Close()
		tx, err := a.db.Writer.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, `UPDATE tgdl_trash SET id=id WHERE 0`); err != nil {
			return err
		}
		for _, stored := range files {
			if !inTrash(stored) {
				outside = true
				continue
			}
			var shared bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tgdl_trash WHERE stored=?1) OR EXISTS(SELECT 1 FROM downloads WHERE file_path=?1)`, stored).Scan(&shared); err != nil {
				return err
			}
			if !shared {
				name := filepath.FromSlash(stored)
				if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
					failures = append(failures, fmt.Errorf("trash cleanup pending for %q: %w", stored, err))
					continue
				}
				_ = root.Remove(filepath.Dir(name))
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_file_cleanup WHERE path=?`, stored); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if outside {
		failures = append(failures, a.drainFileCleanup(ctx))
	}
	return errors.Join(append(failures, a.library.CleanDerived(ctx))...)
}

// emptyTrash deletes up to a chunk of matching entries for good.
func (a *App) emptyTrash(ctx context.Context, limit int, where string, args ...any) (int, error) {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE tgdl_trash SET id=id WHERE 0`); err != nil {
		return 0, err
	}
	ids, err := trashIDs(ctx, tx, `SELECT id FROM tgdl_trash WHERE `+where+` ORDER BY deleted_at,id LIMIT ?`, append(slices.Clone(args), limit)...)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	list, _ := json.Marshal(ids)
	files, err := a.dropTrash(ctx, tx, `id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), a.removeTrashFiles(ctx, files)
}

// trashBytesQuery is the disk space the trash holds: each file once, and
// without those an entry of the library still uses.
const trashBytesQuery = `SELECT COALESCE(SUM(size),0) FROM (SELECT MAX(COALESCE(file_size,0)) AS size FROM tgdl_trash t
	WHERE stored IS NOT NULL AND NOT EXISTS(SELECT 1 FROM downloads WHERE file_path=t.stored) GROUP BY stored)`

func (a *App) trashBytes(ctx context.Context) (n int64, err error) {
	err = a.db.Reader.QueryRowContext(ctx, trashBytesQuery).Scan(&n)
	return n, err
}

// emptyTrashWhile deletes the oldest entries for as long as space is needed.
func (a *App) emptyTrashWhile(ctx context.Context, needed func() bool) (int, error) {
	total := 0
	for ctx.Err() == nil && needed() {
		n, err := a.emptyTrash(ctx, 20, `stored IS NOT NULL`)
		total += n
		if err != nil || n == 0 {
			return total, err
		}
	}
	return total, ctx.Err()
}

func (a *App) wakeTrash() {
	if a.trashWake == nil {
		return
	}
	select {
	case a.trashWake <- struct{}{}:
	default:
	}
}

func (a *App) runTrash(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.trashWake:
		case <-timer.C:
		}
		gone, err := a.sweepTrash(ctx, time.Now())
		if ctx.Err() != nil {
			return
		}
		if a.output != nil {
			if err != nil {
				fmt.Fprintf(a.output, "Trash: %v\n", err)
			}
			if gone > 0 {
				fmt.Fprintf(a.output, "Trash: %d old files deleted for good\n", gone)
			}
		}
		timer.Reset(trashEvery)
	}
}

// sweepTrash ends entries older than the limit, makes room when downloads
// wait for disk space, and moves files that could not be moved before.
func (a *App) sweepTrash(ctx context.Context, now time.Time) (int, error) {
	total := 0
	if days := a.trashDays(ctx); days > 0 {
		for ctx.Err() == nil {
			n, err := a.emptyTrash(ctx, trashChunk, `deleted_at<?`, now.AddDate(0, 0, -days).UnixMilli())
			total += n
			if err != nil {
				return total, err
			}
			if n == 0 {
				break
			}
		}
	}
	if a.monitor != nil {
		if st := a.monitor.DiskStatus(); st.Paused {
			n, err := a.emptyTrashWhile(ctx, func() bool {
				free, err := diskFreeBytes(a.downloadsDir)
				return err == nil && free < st.ResumeBytes
			})
			total += n
			if err != nil {
				return total, err
			}
			a.monitor.RecheckDisk(false)
		}
	}
	if total > 0 {
		a.trashChanged()
	}
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	if err := a.mediaWritable(ctx); err != nil {
		return total, nil
	}
	err := a.moveToTrash(ctx)
	// Folders whose file is gone; one that holds something is not removed.
	if root, openErr := os.OpenRoot(filepath.Join(a.downloadsDir, trashDir)); openErr == nil {
		if dir, openErr := root.Open("."); openErr == nil {
			names, _ := dir.Readdirnames(-1)
			dir.Close()
			for _, name := range names {
				if info, err := root.Lstat(name); err == nil && info.IsDir() {
					_ = root.Remove(name)
				}
			}
		}
		root.Close()
	}
	return total, err
}
