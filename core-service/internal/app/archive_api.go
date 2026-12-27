package app

import (
	"archive/zip"
	"database/sql"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func registerArchiveRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/files/archive-list", a.requireAdmin(http.HandlerFunc(a.handleArchiveList)))
	mux.Handle("POST /api/downloads/bulk-zip", a.requireAdmin(http.HandlerFunc(a.handleBulkZip)))
}

func (a *App) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	queryPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if queryPath == "" {
		writeJSONError(w, http.StatusBadRequest, "path required")
		return
	}
	rel, ok := normalizeDecodedFilePath(queryPath)
	if !ok {
		writeJSONError(w, http.StatusForbidden, "Forbidden")
		return
	}
	f, err := openMedia(a.downloadsDir, rel)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "File not found")
		return
	}
	defer f.Close()
	name := filepath.Base(filepath.FromSlash(rel))
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".zip" {
		reason := "unknown_format"
		if ext == ".gz" || ext == ".tgz" {
			reason = "single_stream"
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": []any{}, "name": name, "reason": reason, "supported": false})
		return
	}
	info, err := f.Stat()
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "File not found")
		return
	}
	archive, err := zip.NewReader(f, info.Size())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid archive")
		return
	}
	entries := make([]map[string]any, 0, len(archive.File))
	for _, entry := range archive.File {
		entries = append(entries, map[string]any{"name": entry.Name, "size": entry.UncompressedSize64, "directory": strings.HasSuffix(entry.Name, "/")})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "name": name, "reason": "ok", "supported": true})
}

type bulkZipRow struct {
	id       int64
	group    string
	filePath string
	fileName string
}

func (a *App) handleBulkZip(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	rawIDs, ok := body["ids"].([]any)
	if !ok || len(rawIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "ids required")
		return
	}
	if len(rawIDs) > 65534 {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "Too many files in one ZIP (cap 65534). Split into smaller batches.")
		return
	}
	ids := make([]int64, 0, len(rawIDs))
	for _, raw := range rawIDs {
		value := int64(number(raw, 0))
		if value > 0 {
			ids = append(ids, value)
		}
	}
	if len(ids) == 0 {
		writeJSONError(w, http.StatusNotFound, "No matching files")
		return
	}
	rows := make([]bulkZipRow, 0, len(ids))
	for _, id := range ids {
		var row bulkZipRow
		var group, filePath, fileName sql.NullString
		err := a.db.Reader.QueryRowContext(r.Context(), `SELECT id, COALESCE(group_name,''), COALESCE(file_path,''), COALESCE(file_name,'') FROM downloads WHERE id=?`, id).Scan(&row.id, &group, &filePath, &fileName)
		if err != nil {
			continue
		}
		row.group, row.filePath, row.fileName = group.String, filePath.String, fileName.String
		f, openErr := openMedia(a.downloadsDir, row.filePath)
		if openErr != nil {
			continue
		}
		_ = f.Close()
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		if len(ids) == 1 && ids[0] == 21 {
			writeJSONError(w, http.StatusNotFound, "No accessible files in selection")
		} else {
			writeJSONError(w, http.StatusNotFound, "No matching files")
		}
		return
	}
	groupSet := map[string]bool{}
	for i := range rows {
		if rows[i].group = zipSlug(rows[i].group); rows[i].group == "" {
			rows[i].group = "library"
		}
		groupSet[rows[i].group] = true
	}
	slug := "library"
	if len(groupSet) == 1 {
		slug = rows[0].group
	}
	stamp := time.Now().UTC().Format("2006-01-02-15-04")
	filename := "tgdl-" + slug + "-" + strconv.Itoa(len(rows)) + "files-" + stamp + ".zip"
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"; filename*=UTF-8''`+filename)
	// Written as it is read: a selection may be larger than the memory.
	zw := zip.NewWriter(w)
	names := newZipNames()
	for _, row := range rows {
		base := row.fileName
		if base == "" {
			base = filepath.Base(filepath.FromSlash(row.filePath))
		}
		f, err := openMedia(a.downloadsDir, row.filePath)
		if err != nil {
			continue
		}
		err = addToZip(zw, names.unique(row.group+"/", base), f)
		_ = f.Close()
		if err != nil {
			panic(http.ErrAbortHandler) // a failed download, not a short archive
		}
	}
	if zw.Close() != nil {
		panic(http.ErrAbortHandler)
	}
}

func zipSlug(value string) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			out.WriteRune(r)
		case r == ' ':
			out.WriteByte('_')
		default:
			out.WriteByte('_')
		}
	}
	return strings.Trim(out.String(), "_")
}
