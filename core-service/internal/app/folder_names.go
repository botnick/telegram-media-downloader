package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
)

// Folder names follow chat names (#136).
//
// A chat's files live under a top folder named after the chat when the file
// was saved, or after its ID while the name was unknown. After a chat name is
// found or changes, new files go to the new folder and the old ones stay
// behind. This moves a chat's files from its old top folders into the folder
// new downloads use, keeping everything below the top folder (media type and
// topic folders) as it is, and updates the catalog in the same step.
//
// Only folders that hold nothing but this chat's files are emptied; files
// of other chats saved into the same folder (deduplicated copies excepted)
// keep it in place. A file is never overwritten: one whose name is already
// taken in the new folder stays where it is and is reported. Archived files
// move inside their archive location when that drive is connected.

// folderPlanFile is one file to move. stored is the catalog value
// (file_path, or archive_path for an archived file).
type folderPlanFile struct {
	stored, from, to string
	location         string // archive location ID; "" = the downloads folder
}

type folderPlanGroup struct {
	id, name, to string
	from         []string
	files        []folderPlanFile
	archived     int
	status       string // "move", "ok", "name_unknown", "shared"
	shared       []string
}

func (g folderPlanGroup) public() map[string]any {
	from := append([]string{}, g.from...)
	shared := append([]string{}, g.shared...)
	return map[string]any{"id": g.id, "name": g.name, "to": g.to, "from": from, "files": len(g.files), "archived": g.archived, "status": g.status, "shared": shared}
}

var placeholderGroupName = regexp.MustCompile(`^Group -?\d+$`)

// folderNameKnown reports whether name is a real chat name, not one of the
// placeholders used while the name was unknown.
func folderNameKnown(id, name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && name != "Unknown" && name != id && !placeholderGroupName.MatchString(name)
}

// splitTop splits a relative slash path into its top folder and the rest.
func splitTop(rel string) (string, string, bool) {
	top, rest, ok := strings.Cut(rel, "/")
	return top, rest, ok && top != "" && rest != ""
}

// folderNamePlan works out, for every chat with files (or only ids), which
// files move where. It only reads.
func (a *App) folderNamePlan(ctx context.Context, ids []string) ([]folderPlanGroup, error) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	configured := map[string]bool{}
	for _, g := range configuredGroupList(cfg) {
		id := toString(g["id"])
		names[id], configured[id] = toString(g["name"]), true
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	type row struct{ group, stored, location string }
	// Pass 1: every catalogued file, by its top folder.
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT group_id,COALESCE(group_name,''),COALESCE(file_path,''),COALESCE(archive_location,''),COALESCE(archive_path,'') FROM downloads
		WHERE group_id IS NOT NULL AND group_id<>'' AND ((file_path IS NOT NULL AND file_path<>'') OR archive_location IS NOT NULL) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	topGroups := map[string]map[string]bool{} // top folder -> chats with files in it
	byGroup := map[string][]row{}
	paths := map[string]map[string]bool{} // chat -> its stored local paths
	for rows.Next() {
		var group, name, stored, location, archived string
		if err = rows.Scan(&group, &name, &stored, &location, &archived); err != nil {
			rows.Close()
			return nil, err
		}
		if !configured[group] && folderNameKnown(group, name) {
			names[group] = name // newest catalog name of a chat no longer in settings
		}
		r := row{group: group, stored: stored}
		if stored == "" {
			r.stored, r.location = archived, location
		}
		rel, ok := catalogRel(r.stored)
		if !ok {
			continue
		}
		top, _, ok := splitTop(rel)
		if !ok {
			continue
		}
		if topGroups[top] == nil {
			topGroups[top] = map[string]bool{}
		}
		topGroups[top][group] = true
		if len(wanted) == 0 || wanted[group] {
			byGroup[group] = append(byGroup[group], r)
			if r.location == "" {
				if paths[group] == nil {
					paths[group] = map[string]bool{}
				}
				paths[group][r.stored] = true
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// A deduplicated copy points other chats at this chat's file; that does
	// not make the folder theirs.
	foreign := func(top, group string) (bool, error) {
		for other := range topGroups[top] {
			if other == group {
				continue
			}
			rows, err := a.db.Reader.QueryContext(ctx, `SELECT COALESCE(file_path,''),archive_location IS NOT NULL FROM downloads WHERE group_id=?`, other)
			if err != nil {
				return false, err
			}
			for rows.Next() {
				var stored string
				var archived bool
				if err = rows.Scan(&stored, &archived); err != nil {
					rows.Close()
					return false, err
				}
				if archived || stored == "" {
					continue
				}
				rel, ok := catalogRel(stored)
				if t, _, ok2 := splitTop(rel); ok && ok2 && t == top && !paths[group][stored] {
					rows.Close()
					return true, nil
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return false, err
			}
		}
		// Archived files of other chats in this folder also keep it.
		for other := range topGroups[top] {
			if other == group {
				continue
			}
			var exists bool
			if err := a.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM downloads WHERE group_id=? AND archive_location IS NOT NULL AND (REPLACE(archive_path,char(92),'/')=? OR REPLACE(archive_path,char(92),'/') LIKE ? ESCAPE '\'))`,
				other, top, likePrefix(top+"/")).Scan(&exists); err != nil {
				return false, err
			}
			if exists {
				return true, nil
			}
		}
		return false, nil
	}
	groupIDs := make([]string, 0, len(byGroup))
	for id := range byGroup {
		groupIDs = append(groupIDs, id)
	}
	sort.Strings(groupIDs)
	plans := make([]folderPlanGroup, 0, len(groupIDs))
	for _, id := range groupIDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		plan := folderPlanGroup{id: id, name: names[id], status: "ok"}
		if !folderNameKnown(id, plan.name) {
			plan.status = "name_unknown"
			plans = append(plans, plan)
			continue
		}
		plan.to = download.GroupFolder(id, plan.name)
		owned := map[string]bool{}
		seen := map[string]bool{}
		for _, r := range byGroup[id] {
			rel, _ := catalogRel(r.stored)
			top, rest, _ := splitTop(rel)
			if top == plan.to || seen[r.location+"\x00"+r.stored] {
				continue
			}
			mine, checked := owned[top]
			if !checked {
				shared, err := foreign(top, id)
				if err != nil {
					return nil, err
				}
				mine, owned[top] = !shared, !shared
				if shared {
					plan.shared = append(plan.shared, top)
				} else {
					plan.from = append(plan.from, top)
				}
			}
			if !mine {
				continue
			}
			seen[r.location+"\x00"+r.stored] = true
			plan.files = append(plan.files, folderPlanFile{stored: r.stored, from: rel, to: plan.to + "/" + rest, location: r.location})
			if r.location != "" {
				plan.archived++
			}
		}
		switch {
		case len(plan.files) > 0:
			plan.status = "move"
		case len(plan.shared) > 0:
			plan.status = "shared"
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

func likePrefix(prefix string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(prefix) + "%"
}

func (a *App) handleFolderNamesPlan(w http.ResponseWriter, r *http.Request) {
	plans, err := a.folderNamePlan(r.Context(), nil)
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	out := []any{}
	files := 0
	for _, p := range plans {
		if p.status == "ok" {
			continue
		}
		out = append(out, p.public())
		files += len(p.files)
	}
	writeJSON(w, 200, map[string]any{"chats": out, "files": files})
}

func (a *App) handleFolderNamesApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs     []string `json:"ids"`
		Confirm bool     `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSONError(w, 400, "invalid JSON body")
		return
	}
	if !body.Confirm {
		writeJSONError(w, 400, "confirm required")
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > 10000 {
		writeJSONError(w, 400, "choose the chats whose folders to rename")
		return
	}
	a.startTelegramMaintenance(w, "folderNames", "folder_names", "Folder renaming already in progress", func(progress func(map[string]any)) (map[string]any, error) {
		return a.renameChatFolders(a.ctx, body.IDs, progress)
	})
}

// renameChatFolders moves the chosen chats' files.
func (a *App) renameChatFolders(ctx context.Context, ids []string, progress func(map[string]any)) (map[string]any, error) {
	return a.whilePaused(ctx, progress, func() (map[string]any, error) { return a.moveChatFolders(ctx, ids, progress) })
}

// whilePaused moves files with downloads paused, so no download writes into a
// folder while it is renamed.
func (a *App) whilePaused(ctx context.Context, progress func(map[string]any), move func() (map[string]any, error)) (map[string]any, error) {
	progress(map[string]any{"stage": "pausing", "processed": 0, "total": 0})
	a.monitorOp.Lock()
	defer a.monitorOp.Unlock()
	if err := a.beginRecoveryWrite(); err != nil {
		return nil, err
	}
	defer a.endRecoveryWrite()
	resume, err := a.stopForRecovery(ctx)
	if err != nil {
		return nil, err
	}
	a.mediaMu.Lock()
	result, err := move()
	a.mediaMu.Unlock()
	a.endRecoveryWrite()
	if resume && a.ctx.Err() == nil && !a.purgePending() {
		err = errors.Join(err, a.resumeAfterRecovery())
	}
	return result, err
}

func (a *App) moveChatFolders(ctx context.Context, ids []string, progress func(map[string]any)) (map[string]any, error) {
	plans, err := a.folderNamePlan(ctx, ids)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, p := range plans {
		total += len(p.files)
	}
	downloads, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		return nil, err
	}
	defer downloads.Close()
	archives := map[string]*os.Root{}
	defer func() {
		for _, root := range archives {
			if root != nil {
				root.Close()
			}
		}
	}()
	archiveRoot := func(id string) *os.Root {
		if root, ok := archives[id]; ok {
			return root
		}
		archives[id] = nil
		if l, err := a.archiveLocation(ctx, id); err == nil && archiveLocationOnline(l) {
			if root, err := os.OpenRoot(l.Path); err == nil {
				archives[id] = root
			}
		}
		return archives[id]
	}
	results := []any{}
	moved, skipped, processed := 0, 0, 0
	report := func() {
		progress(map[string]any{"stage": "moving", "processed": processed, "total": total, "moved": moved})
	}
	report()
	for _, plan := range plans {
		item := map[string]any{"id": plan.id, "name": plan.name, "to": plan.to, "status": plan.status, "moved": 0, "skipped": map[string]int{}}
		reasons := item["skipped"].(map[string]int)
		groupMoved := 0
		emptied := map[*os.Root]map[string]bool{}
		for _, file := range plan.files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			root := downloads
			if file.location != "" {
				root = archiveRoot(file.location)
			}
			reason := ""
			if root == nil {
				reason = "archive_offline"
			} else {
				reason, err = a.moveChatFile(ctx, root, file)
				if err != nil {
					return nil, fmt.Errorf("rename %s: %w", file.from, err)
				}
			}
			processed++
			if reason != "" {
				reasons[reason]++
				skipped++
			} else {
				groupMoved++
				moved++
				top, _, _ := splitTop(file.from)
				if emptied[root] == nil {
					emptied[root] = map[string]bool{}
				}
				emptied[root][top] = true
			}
			if processed%50 == 0 {
				report()
			}
		}
		for root, tops := range emptied {
			for top := range tops {
				removeEmptyDirs(root, top)
			}
		}
		item["moved"] = groupMoved
		results = append(results, item)
		if groupMoved > 0 {
			a.logf("folder names: moved %d files of chat %s into %q", groupMoved, plan.id, plan.to)
		}
	}
	report()
	return map[string]any{"moved": moved, "skipped": skipped, "chats": results}, nil
}

// moveChatFile renames one file and points the catalog at its new place. A
// skip reason is returned for a file left where it is; an error stops the
// job after the file was put back.
func (a *App) moveChatFile(ctx context.Context, root *os.Root, file folderPlanFile) (string, error) {
	from, to := filepath.FromSlash(file.from), filepath.FromSlash(file.to)
	info, err := root.Lstat(from)
	if err != nil {
		return "missing", nil
	}
	if !info.Mode().IsRegular() {
		return "not_a_file", nil
	}
	if file.location == "" {
		var saving bool
		if err := a.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tgdl_ingest_files WHERE path=? OR path=?)`, file.stored, file.from).Scan(&saving); err != nil {
			return "", err
		}
		if saving {
			return "being_saved", nil
		}
	}
	if _, err := root.Lstat(to); err == nil {
		return "name_taken", nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := root.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return "", err
	}
	// No directory on the new path may be a symlink (same rule as downloads).
	prefix := ""
	for _, part := range strings.Split(filepath.Dir(to), string(filepath.Separator)) {
		prefix = filepath.Join(prefix, part)
		if info, err := root.Lstat(prefix); err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "symlink", nil
		}
	}
	if err := root.Rename(from, to); err != nil {
		// Windows refuses to rename a file another program has open.
		a.logf("folder names: rename %s: %v", file.from, err)
		return "in_use", nil
	}
	if err := a.repointChatFile(ctx, file); err != nil {
		if back := root.Rename(to, from); back != nil {
			return "", errors.Join(err, fmt.Errorf("put %s back: %w", file.from, back))
		}
		return "", err
	}
	return "", nil
}

func (a *App) repointChatFile(ctx context.Context, file folderPlanFile) error {
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if file.location != "" {
		if _, err = tx.ExecContext(ctx, `UPDATE downloads SET archive_path=? WHERE archive_location=? AND archive_path=?`, file.to, file.location, file.stored); err != nil {
			return err
		}
		return tx.Commit()
	}
	var res sql.Result
	if res, err = tx.ExecContext(ctx, `UPDATE downloads SET file_path=? WHERE file_path=?`, file.to, file.stored); err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("the catalog entry changed while its file was moved")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE OR REPLACE tgdl_verified_media SET path=? WHERE path=?`, file.to, file.stored); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tgdl_forward_queue SET file_path=? WHERE file_path=?`, file.to, file.stored); err != nil {
		return err
	}
	return tx.Commit()
}

// removeEmptyDirs removes the empty folders left under top, deepest first.
// Folders that still hold anything stay.
func removeEmptyDirs(root *os.Root, top string) {
	dirs := []string{}
	_ = fs.WalkDir(root.FS(), top, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return strings.Count(dirs[i], "/") > strings.Count(dirs[j], "/") })
	for _, d := range dirs {
		_ = root.Remove(filepath.FromSlash(path.Clean(d)))
	}
}
