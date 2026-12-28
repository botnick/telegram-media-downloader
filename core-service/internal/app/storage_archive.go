package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Archive locations keep downloaded files on other storage (an external
// drive, a second disk, a NAS mount) while their catalog entries stay in the
// library. An archived entry has file_path NULL — so every scan, dedup lookup,
// mirror backup and disk rotation already leaves it alone — plus
// archive_location, archive_path (the same relative path the file had under
// the downloads folder) and archived_at. Archived entries are never pruned
// and never downloaded again on their own.

// ArchiveLocation is a folder on the server that holds archived files.
type ArchiveLocation struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	CreatedAt int64  `json:"createdAt"`
}

var (
	errArchiveLocationUnknown  = errors.New("archive location not found")
	errArchiveLocationOffline  = errors.New("archive location is not available (drive not connected?)")
	errArchiveLocationFull     = errors.New("the archive location is full")
	errArchiveDestinationTaken = errors.New("a different file already exists at the archive destination")
	errArchiveCopyMismatch     = errors.New("archive copy does not match the original")
)

func (a *App) archiveLocations(ctx context.Context) ([]ArchiveLocation, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT id,name,path,created_at FROM archive_locations ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArchiveLocation
	for rows.Next() {
		var l ArchiveLocation
		if err := rows.Scan(&l.ID, &l.Name, &l.Path, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (a *App) archiveLocation(ctx context.Context, id string) (ArchiveLocation, error) {
	var l ArchiveLocation
	err := a.db.Reader.QueryRowContext(ctx, `SELECT id,name,path,created_at FROM archive_locations WHERE id=?`, id).Scan(&l.ID, &l.Name, &l.Path, &l.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return l, errArchiveLocationUnknown
	}
	return l, err
}

// archiveLocationOnline reports whether the folder is there and readable. A
// disconnected drive usually leaves an empty mount point behind, so a
// location also carries a marker file written when it was added.
func archiveLocationOnline(l ArchiveLocation) bool {
	info, err := os.Stat(l.Path)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(l.Path, archiveMarkerName))
	return err == nil
}

const archiveMarkerName = ".tgdl-archive"

// validateArchivePath checks a new location: an existing, writable folder
// that does not overlap the downloads or data folders.
func (a *App) validateArchivePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return "", errors.New("enter the full path of a folder on the server")
	}
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return "", errors.New("the folder does not exist on the server")
	}
	for _, other := range []string{a.downloadsDir, a.dataDir} {
		if other == "" {
			continue
		}
		o := filepath.Clean(other)
		if resolved, err := filepath.EvalSymlinks(o); err == nil {
			o = resolved
		}
		if pathWithin(clean, o) || pathWithin(o, clean) {
			return "", errors.New("the archive folder must be outside the downloads and data folders")
		}
	}
	probe, err := os.CreateTemp(clean, ".tgdl-write-test-*")
	if err != nil {
		return "", errors.New("the folder is not writable by the server")
	}
	name := probe.Name()
	probe.Close()
	_ = os.Remove(name)
	return clean, nil
}

func pathWithin(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func (a *App) addArchiveLocation(ctx context.Context, name, path string) (ArchiveLocation, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return ArchiveLocation{}, errors.New("enter a name of up to 80 characters")
	}
	clean, err := a.validateArchivePath(path)
	if err != nil {
		return ArchiveLocation{}, err
	}
	id, err := randomID()
	if err != nil {
		return ArchiveLocation{}, err
	}
	l := ArchiveLocation{ID: id[:12], Name: name, Path: clean, CreatedAt: time.Now().Unix()}
	// The marker tells a mounted drive from the empty mount point it leaves.
	if err := os.WriteFile(filepath.Join(clean, archiveMarkerName), []byte("tgdl archive location "+l.ID+"\n"), 0o644); err != nil && !errors.Is(err, fs.ErrExist) {
		return ArchiveLocation{}, fmt.Errorf("cannot write to the folder: %w", err)
	}
	if _, err := a.db.Writer.ExecContext(ctx, `INSERT INTO archive_locations(id,name,path,created_at) VALUES(?,?,?,?)`, l.ID, l.Name, l.Path, l.CreatedAt); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ArchiveLocation{}, errors.New("this folder is already an archive location")
		}
		return ArchiveLocation{}, err
	}
	return l, nil
}

// removeArchiveLocation refuses while files are archived there: their
// entries would point nowhere.
func (a *App) removeArchiveLocation(ctx context.Context, id string) error {
	var n int
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads WHERE archive_location=?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%d files are archived here; restore them first", n)
	}
	a.archiveRulesMu.Lock()
	defer a.archiveRulesMu.Unlock()
	if rules, err := a.archiveRules.load(ctx); err != nil {
		return err
	} else if rules.uses(id) {
		return errors.New("files are archived here by themselves; choose another location for them first")
	}
	res, err := a.db.Writer.ExecContext(ctx, `DELETE FROM archive_locations WHERE id=?`, id)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return errArchiveLocationUnknown
	}
	return nil
}

// catalogRel turns a stored file_path into the relative path under the
// downloads folder. Absolute and cluster paths are not archivable.
func catalogRel(stored string) (string, bool) {
	rel := strings.ReplaceAll(stored, "\\", "/")
	for strings.HasPrefix(rel, "data/downloads/") {
		rel = strings.TrimPrefix(rel, "data/downloads/")
	}
	if rel == "" || strings.HasPrefix(rel, "_clusterref/") || strings.ContainsRune(rel, 0) || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", false
	}
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))), true
}

// copyVerified copies src into root/rel through a temporary file, syncs
// it, renames it into place and re-reads it to compare SHA-256 with the
// bytes that were read from src. An identical file already in place counts
// as copied; a different one is never overwritten.
func copyVerified(ctx context.Context, src *os.File, root *os.Root, rel string) (string, error) {
	name := filepath.FromSlash(rel)
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	srcSum, err := fileSHA256(ctx, src)
	if err != nil {
		return "", err
	}
	if existing, err := root.Open(name); err == nil {
		sum, err := fileSHA256(ctx, existing)
		existing.Close()
		if err != nil {
			return "", err
		}
		if sum != srcSum {
			return "", errArchiveDestinationTaken
		}
		return srcSum, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmpName := filepath.Join(filepath.Dir(name), ".tgdl-part-"+hex.EncodeToString(suffix[:]))
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(tmp, readerWithContext{ctx, src})
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	if err := root.Rename(tmpName, name); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	if dir, err := root.Open(filepath.Dir(name)); err == nil {
		_ = dir.Sync()
		dir.Close()
	}
	written, err := root.Open(name)
	if err != nil {
		return "", err
	}
	sum, err := fileSHA256(ctx, written)
	written.Close()
	if err != nil {
		return "", err
	}
	if sum != srcSum {
		_ = root.Remove(name)
		return "", errArchiveCopyMismatch
	}
	return srcSum, nil
}

type readerWithContext struct {
	ctx context.Context
	r   io.Reader
}

func (r readerWithContext) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func fileSHA256(ctx context.Context, f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, readerWithContext{ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// archiveOne moves one catalog entry's file into the location. The entry
// switches to archived in the same transaction that queues the original
// for deletion, so a crash leaves either a local entry (and at worst a
// verified spare copy in the archive) or an archived one.
func (a *App) archiveOne(ctx context.Context, l ArchiveLocation, root *os.Root, id int64) error {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	var stored string
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT file_path FROM downloads WHERE id=? AND file_path IS NOT NULL AND file_path<>'' AND archive_location IS NULL`, id).Scan(&stored); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errArchiveSkip("not a local file")
		}
		return err
	}
	rel, ok := catalogRel(stored)
	if !ok {
		return errArchiveSkip("stored outside the downloads folder")
	}
	src, err := openMedia(a.downloadsDir, rel)
	if err != nil {
		return errArchiveSkip("file is not in the downloads folder")
	}
	defer src.Close()
	if _, err := copyVerified(ctx, src, root, rel); err != nil {
		return err
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var backupPending bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM backup_jobs WHERE download_id=? AND status<>'done') OR EXISTS(
		SELECT 1 FROM backup_destinations d LEFT JOIN backup_jobs j ON j.destination_id=d.id AND j.download_id=?
		WHERE d.enabled=1 AND d.mode='mirror' AND (j.id IS NULL OR j.status<>'done'))`, id, id).Scan(&backupPending); err != nil {
		return err
	}
	if backupPending {
		return errArchiveSkip("a backup still needs the local file; try again after it finishes")
	}
	res, err := tx.ExecContext(ctx, `UPDATE downloads SET file_path=NULL, archive_location=?, archive_path=?, archived_at=? WHERE id=? AND file_path=? AND archive_location IS NULL`,
		l.ID, rel, time.Now().Unix(), id, stored)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errArchiveSkip("the entry changed while it was being archived")
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_file_cleanup(path) VALUES(?)`, stored); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM tgdl_archive_keep WHERE download_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// restoreOne copies an archived file back into the downloads folder and
// makes the entry local again. The archive copy is removed afterwards.
func (a *App) restoreOne(ctx context.Context, downloads *os.Root, id int64) error {
	a.mediaMu.RLock()
	defer a.mediaMu.RUnlock()
	var locID, rel string
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT archive_location,archive_path FROM downloads WHERE id=? AND archive_location IS NOT NULL`, id).Scan(&locID, &rel); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errArchiveSkip("not archived")
		}
		return err
	}
	l, err := a.archiveLocation(ctx, locID)
	if err != nil {
		return err
	}
	if !archiveLocationOnline(l) {
		return errArchiveLocationOffline
	}
	src, err := openMedia(l.Path, rel)
	if err != nil {
		return errArchiveSkip("the file is missing from the archive location")
	}
	defer src.Close()
	if _, err := copyVerified(ctx, src, downloads, rel); err != nil {
		return err
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE downloads SET file_path=?, archive_location=NULL, archive_path=NULL, archived_at=NULL WHERE id=? AND archive_location=? AND archive_path=?`, rel, id, locID, rel)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errArchiveSkip("the entry changed while it was being restored")
	}
	// It was wanted here: no rule takes it away again.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tgdl_archive_keep(download_id) VALUES(?)`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Another entry may be of the same file.
	var others int
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads WHERE archive_location=? AND archive_path=?`, locID, rel).Scan(&others); err != nil || others > 0 {
		return nil
	}
	if archive, err := os.OpenRoot(l.Path); err == nil {
		_ = archive.Remove(filepath.FromSlash(rel))
		archive.Close()
	}
	return nil
}

type errArchiveSkip string

func (e errArchiveSkip) Error() string { return string(e) }

// archiveInsteadOfPrune is asked before a missing file's entry is deleted.
// When the file sits at the same relative path in a connected archive
// location (moved there by hand), the entry becomes archived instead.
func (a *App) archiveInsteadOfPrune(ctx context.Context, tx *sql.Tx, id int64, stored string, size int64) (bool, error) {
	rel, ok := catalogRel(stored)
	if !ok {
		return false, nil
	}
	locations, err := a.archiveLocations(ctx)
	if err != nil || len(locations) == 0 {
		return false, err
	}
	for _, l := range locations {
		if !archiveLocationOnline(l) {
			continue
		}
		f, err := openMedia(l.Path, rel)
		if err != nil {
			continue
		}
		info, statErr := f.Stat()
		f.Close()
		if statErr != nil || info.Size() <= 0 || (size > 0 && info.Size() != size) {
			continue
		}
		res, err := tx.ExecContext(ctx, `UPDATE downloads SET file_path=NULL, archive_location=?, archive_path=?, archived_at=? WHERE id=? AND file_path=?`,
			l.ID, rel, time.Now().Unix(), id, stored)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n == 1, nil
	}
	return false, nil
}

// anyArchiveLocationOffline reports whether a configured location is not
// reachable: the sweep must not decide that a file was deleted while the
// drive it may have been moved to is disconnected.
func (a *App) anyArchiveLocationOffline(ctx context.Context) bool {
	locations, err := a.archiveLocations(ctx)
	if err != nil {
		return true
	}
	for _, l := range locations {
		if !archiveLocationOnline(l) {
			return true
		}
	}
	return false
}

// openArchived opens the archive copy of an archived entry by its relative
// path, when its location is connected.
func (a *App) openArchived(ctx context.Context, rel string) (*os.File, error) {
	var locID string
	err := a.db.Reader.QueryRowContext(ctx, `SELECT archive_location FROM downloads WHERE archive_path=? AND archive_location IS NOT NULL LIMIT 1`, rel).Scan(&locID)
	if err != nil {
		return nil, fs.ErrNotExist
	}
	l, err := a.archiveLocation(ctx, locID)
	if err != nil || !archiveLocationOnline(l) {
		return nil, fs.ErrNotExist
	}
	return openMedia(l.Path, rel)
}

type archiveLocationView struct {
	name   string
	online bool
}

// describeArchived fills the library item of an entry without a local file:
// storage is "archived" (location connected), "offline" (location not
// connected) or "missing" (no file anywhere, e.g. deleted after forwarding).
func (a *App) describeArchived(q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, ctx context.Context, id int64, item map[string]any, cache map[string]archiveLocationView) {
	var locID, rel sql.NullString
	var at sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT archive_location,archive_path,archived_at FROM downloads WHERE id=?`, id).Scan(&locID, &rel, &at); err != nil || !locID.Valid {
		item["storage"] = "missing"
		return
	}
	view, ok := cache[locID.String]
	if !ok {
		if l, err := a.archiveLocation(ctx, locID.String); err == nil {
			view = archiveLocationView{name: l.Name, online: archiveLocationOnline(l)}
		}
		cache[locID.String] = view
	}
	item["path"], item["fullPath"] = rel.String, rel.String
	item["archiveLocation"] = map[string]any{"id": locID.String, "name": view.name}
	item["archivedAt"] = at.Int64
	if view.online {
		item["storage"] = "archived"
	} else {
		item["storage"] = "offline"
	}
}
