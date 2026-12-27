package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
)

// File names (download.nameTemplate, internal/download/names.go): what a
// template makes of files in the library, and giving them those names. Chat,
// type and topic folders stay; what comes after them follows the template.

func nameTemplate(cfg map[string]any) string {
	dl, _ := cfg["download"].(map[string]any)
	template, _ := dl["nameTemplate"].(string)
	if download.CheckTemplate(template) != nil {
		return "" // written into the file by hand
	}
	return template
}

type namedFile struct {
	folderPlanFile
	item download.Item
}

// namedFiles reads files with what a name can be made of. A file that several
// messages share is named after the first.
func (a *App) namedFiles(ctx context.Context, where string, args ...any) ([]namedFile, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT MIN(d.id),COALESCE(NULLIF(d.file_path,''),d.archive_path),CASE WHEN COALESCE(d.file_path,'')='' THEN d.archive_location ELSE '' END,
		d.group_id,COALESCE(d.group_name,''),d.message_id,COALESCE(d.file_name,''),COALESCE(d.file_type,''),COALESCE(d.topic_name,''),COALESCE(d.caption,''),
		COALESCE(NULLIF(d.posted_at,0),CAST(strftime('%s',d.created_at) AS INTEGER),0)
		FROM downloads d WHERE (COALESCE(d.file_path,'')<>'' OR (d.archive_location IS NOT NULL AND COALESCE(d.archive_path,'')<>''))
		AND COALESCE(d.file_path,'') NOT LIKE '\_clusterref/%' ESCAPE '\' GROUP BY 2,3 `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []namedFile
	for rows.Next() {
		var f namedFile
		var id int64
		var location sql.NullString
		if err := rows.Scan(&id, &f.stored, &location, &f.item.GroupID, &f.item.GroupName, &f.item.MessageID, &f.item.Name, &f.item.Type, &f.item.TopicName, &f.item.Post.Caption, &f.item.Post.Date); err != nil {
			return nil, err
		}
		f.location = location.String
		name, err := mediaName(f.stored)
		if err != nil {
			continue
		}
		f.from = strings.ReplaceAll(name, `\`, "/")
		if f.item.Name == "" || path.Ext(f.item.Name) == "" {
			f.item.Name = strings.TrimSuffix(f.item.Name, path.Ext(f.item.Name)) + path.Ext(f.from)
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

var (
	typeFolders = []string{"images", "videos", "audio", "stickers", "gifs", "documents"}
	topicFolder = regexp.MustCompile(` \(\d+\)$`)
	copyNumber  = regexp.MustCompile(` \(\d+\)$`)
)

// fileNameFor is where the template puts a file; empty for one that is not
// in the folders of the app.
func fileNameFor(template string, f namedFile) string {
	parts := strings.Split(f.from, "/")
	keep := 0
	for i, part := range parts[:len(parts)-1] {
		if i > 0 && slices.Contains(typeFolders, part) {
			keep = i + 1
			break
		}
	}
	if keep == 0 {
		return ""
	}
	if keep < len(parts)-1 && f.item.TopicName != "" && topicFolder.MatchString(parts[keep]) {
		keep++
	}
	folders, file := download.RenderName(template, f.item)
	return path.Join(append(append(slices.Clone(parts[:keep]), folders...), file)...)
}

// sameName reports whether a file has the wanted name already, or the one a
// second file of that name gets.
func sameName(from, wanted string) bool {
	if from == wanted {
		return true
	}
	extension := path.Ext(from)
	return copyNumber.ReplaceAllString(strings.TrimSuffix(from, extension), "")+extension == wanted
}

// handleFileNamesPreview shows a template on files of the library.
func (a *App) handleFileNamesPreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Template string `json:"template"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if err := download.CheckTemplate(body.Template); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "BAD_TEMPLATE"})
		return
	}
	// The newest of each kind, those with a caption first.
	var examples []map[string]string
	total := 0
	for _, kind := range []string{"photo", "video", "document", "audio"} {
		files, err := a.namedFiles(r.Context(), `HAVING MIN(d.id) IN (SELECT id FROM (SELECT id FROM downloads WHERE file_type=? AND COALESCE(caption,'')<>'' ORDER BY id DESC LIMIT 1) UNION ALL SELECT id FROM (SELECT id FROM downloads WHERE file_type=? ORDER BY id DESC LIMIT 1)) ORDER BY COALESCE(d.caption,'')='' LIMIT 1`, kind, kind)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "the files could not be read")
			return
		}
		for _, f := range files {
			if to := fileNameFor(body.Template, f); to != "" && body.Template != "" {
				examples = append(examples, map[string]string{"from": f.from, "to": to})
			}
		}
	}
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM downloads WHERE COALESCE(file_path,'')<>'' OR archive_location IS NOT NULL`).Scan(&total); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the files could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"examples": examples, "files": total})
}

func (a *App) handleFileNamesApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil || !body.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirm required")
		return
	}
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the settings could not be read")
		return
	}
	template := nameTemplate(cfg)
	if template == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "choose how files are named first", "code": "NO_TEMPLATE"})
		return
	}
	a.startTelegramMaintenance(w, "fileNames", "file_names", "Files are already being renamed", func(progress func(map[string]any)) (map[string]any, error) {
		return a.whilePaused(a.ctx, progress, func() (map[string]any, error) { return a.renameFiles(a.ctx, template, progress) })
	})
}

// renameFiles gives the files of the library the names of the template.
func (a *App) renameFiles(ctx context.Context, template string, progress func(map[string]any)) (map[string]any, error) {
	files, err := a.namedFiles(ctx, `ORDER BY MIN(d.id)`)
	if err != nil {
		return nil, err
	}
	roots := map[string]*os.Root{}
	defer func() {
		for _, root := range roots {
			if root != nil {
				_ = root.Close()
			}
		}
	}()
	open := func(location string) *os.Root {
		if root, ok := roots[location]; ok {
			return root
		}
		roots[location] = nil
		folder := a.downloadsDir
		if location != "" {
			l, err := a.archiveLocation(ctx, location)
			if err != nil || !archiveLocationOnline(l) {
				return nil
			}
			folder = l.Path
		}
		if root, err := os.OpenRoot(folder); err == nil {
			roots[location] = root
		}
		return roots[location]
	}
	moved, reasons := 0, map[string]int{}
	left := map[*os.Root]map[string]bool{}
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i%50 == 0 {
			progress(map[string]any{"stage": "moving", "processed": i, "total": len(files), "moved": moved})
		}
		wanted := fileNameFor(template, file)
		if wanted == "" {
			reasons["elsewhere"]++
			continue
		}
		if sameName(file.from, wanted) {
			continue
		}
		root := open(file.location)
		if root == nil {
			reasons["archive_offline"]++
			continue
		}
		reason := "name_taken"
		for n := 1; n <= 1000 && reason == "name_taken"; n++ {
			file.to = path.Join(path.Dir(wanted), download.Numbered(path.Base(wanted), n))
			if file.location == "" {
				if taken, err := a.library.Taken(ctx, file.to); err != nil {
					return nil, err
				} else if taken {
					continue
				}
			}
			if reason, err = a.moveChatFile(ctx, root, file.folderPlanFile); err != nil {
				return nil, fmt.Errorf("rename %s: %w", file.from, err)
			}
		}
		if reason != "" {
			reasons[reason]++
			continue
		}
		moved++
		if left[root] == nil {
			left[root] = map[string]bool{}
		}
		top, _, _ := splitTop(file.from)
		left[root][top] = true
	}
	for root, tops := range left {
		for top := range tops {
			removeEmptyDirs(root, top)
		}
	}
	progress(map[string]any{"stage": "moving", "processed": len(files), "total": len(files), "moved": moved})
	a.logf("file names: renamed %d of %d files", moved, len(files))
	return map[string]any{"moved": moved, "skipped": reasons}, nil
}
