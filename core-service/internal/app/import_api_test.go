package app

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func importReq(t *testing.T, a *App, token, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func writeImportFile(t *testing.T, dir, rel, content string) importFile {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return importFile{Rel: rel, Name: filepath.Base(p), Size: int64(len(content))}
}

// seedImport puts a finished scan in place, as runImportScan would.
func seedImport(a *App, folder string, files []importFile, media []importMedia) {
	j := &importJob{ID: "t", GroupID: archiveGroup, GroupName: "Archive chat", Folder: folder, State: "ready", StartedAt: 1}
	a.importPlacement(context.Background(), j)
	owned, _ := a.importMarkOwned(context.Background(), archiveGroup, media)
	r := matchImport(files, media)
	importDropOwned(&r, files, owned)
	j.files, j.media, j.result = files, media, &r
	a.imports.job = j
}

func waitImport(t *testing.T, a *App) *importJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.imports.mu.Lock()
		j := a.imports.job
		state := j.State
		a.imports.mu.Unlock()
		if state != "applying" && state != "scanning" {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("import did not finish")
	return nil
}

func importRow(t *testing.T, a *App, messageID int64) (path, hash, kind, mediaID sql.NullString, archived sql.NullString) {
	t.Helper()
	if err := a.db.Reader.QueryRow(`SELECT file_path,file_hash,telegram_media_kind,telegram_media_id,archive_location FROM downloads WHERE group_id=? AND message_id=?`, archiveGroup, messageID).Scan(&path, &hash, &kind, &mediaID, &archived); err != nil {
		t.Fatalf("row %d: %v", messageID, err)
	}
	return
}

func TestImportCopyMoveAndReview(t *testing.T) {
	a, token := archiveTestApp(t, false)
	src := t.TempDir()
	files := []importFile{
		writeImportFile(t, src, "vids/Holiday Video.mp4", "video-bytes"),
		writeImportFile(t, src, "same-size-a.jpg", "photoAA"),
		writeImportFile(t, src, "unrelated.txt", "nothing"),
	}
	media := []importMedia{
		{MessageID: 10, Name: "Holiday Video.mp4", Type: "video", Kind: "document", MediaID: "555", Size: 11, Mime: "video/mp4"},
		{MessageID: 11, Name: "photo_1.jpg", Type: "photo", Kind: "photo", MediaID: "777", Size: 7},
		{MessageID: 12, Name: "photo_2.jpg", Type: "photo", Kind: "photo", MediaID: "778", Size: 7},
	}
	seedImport(a, src, files, media)

	code, body := importReq(t, a, token, "GET", "/api/import", "")
	if code != 200 || !strings.Contains(body, `"matched":1`) || !strings.Contains(body, `"review":1`) || !strings.Contains(body, `"unmatched":1`) {
		t.Fatalf("status %d %s", code, body)
	}
	// A pick that is not one of the file's candidates is refused.
	if code, body = importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"copy","picks":[{"file":"same-size-a.jpg","messageId":10}]}`); code != 400 {
		t.Fatalf("bad pick accepted %d %s", code, body)
	}
	// In place is refused: the folder is not inside the downloads folder.
	if code, _ = importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"in_place","matched":true}`); code != 400 {
		t.Fatalf("in_place outside downloads = %d", code)
	}
	code, body = importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"copy","matched":true,"picks":[{"file":"same-size-a.jpg","messageId":12}]}`)
	if code != 202 {
		t.Fatalf("apply %d %s", code, body)
	}
	j := waitImport(t, a)
	if j.State != "done" || j.Applied.Done != 2 || j.Applied.Failed != 0 {
		t.Fatalf("applied %+v", j.Applied)
	}
	p, hash, kind, id, _ := importRow(t, a, 10)
	if p.String != "Archive chat/videos/Holiday Video.mp4" || len(hash.String) != 64 || kind.String != "document" || id.String != "555" {
		t.Fatalf("video row %v %v %v %v", p, hash, kind, id)
	}
	if b, err := os.ReadFile(filepath.Join(a.downloadsDir, "Archive chat/videos/Holiday Video.mp4")); err != nil || string(b) != "video-bytes" {
		t.Fatalf("copied file %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(src, "vids/Holiday Video.mp4")); err != nil {
		t.Fatal("copy removed the original")
	}
	if p, _, _, id, _ := importRow(t, a, 12); p.String != "Archive chat/images/same-size-a.jpg" || id.String != "778" {
		t.Fatalf("reviewed row %v %v", p, id)
	}
	// Applied entries leave the lists; a second apply of the same match is
	// rejected as empty.
	if code, _ = importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"copy","matched":true}`); code != 400 {
		t.Fatalf("second apply = %d", code)
	}

	// A new scan of the same folder: everything registered is "already".
	seedImport(a, src, files, media)
	if r := a.imports.job.result; len(r.Already) != 2 || len(r.Matched) != 0 {
		t.Fatalf("rescan %+v", r)
	}

	// Move: a different file already holds the name, so the message ID is
	// added; the original is gone.
	src2 := t.TempDir()
	moved := []importFile{writeImportFile(t, src2, "Holiday Video.mp4", "other-video")}
	seedImport(a, src2, moved, []importMedia{{MessageID: 20, Name: "Holiday Video.mp4", Type: "video", Kind: "document", MediaID: "999", Size: 11}})
	if code, body = importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"move","matched":true}`); code != 202 {
		t.Fatalf("move %d %s", code, body)
	}
	if j := waitImport(t, a); j.Applied.Done != 1 {
		t.Fatalf("move %+v", j.Applied)
	}
	if p, _, _, _, _ := importRow(t, a, 20); p.String != "Archive chat/videos/Holiday Video_20.mp4" {
		t.Fatalf("moved row %v", p)
	}
	if _, err := os.Stat(filepath.Join(src2, "Holiday Video.mp4")); !os.IsNotExist(err) {
		t.Fatal("move kept the original")
	}
}

// A file is in the library with its row, or where it was.
func TestImportMoveIsWholeOrNot(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	src := t.TempDir()
	f := writeImportFile(t, src, "a.mp4", "video-bytes")
	m := importMedia{MessageID: 10, Name: "a.mp4", Type: "video", Size: 11}
	root, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	move := func(ctx context.Context) error {
		return a.importOne(ctx, root, importModeMove, src, "", "", "", archiveGroup, "Chat", f, m)
	}
	stayed := func() {
		t.Helper()
		if raw, err := os.ReadFile(filepath.Join(src, "a.mp4")); err != nil || string(raw) != "video-bytes" {
			t.Fatalf("the original is gone: %v", err)
		}
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if move(stopped) == nil {
		t.Fatal("went on after it was cancelled")
	}
	stayed()
	for _, stmt := range []string{`CREATE TRIGGER refuse BEFORE INSERT ON downloads BEGIN SELECT RAISE(ABORT,'no'); END`, `DROP TRIGGER refuse`} {
		if _, err := a.db.Writer.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
		if err := move(t.Context()); (err == nil) != strings.HasPrefix(stmt, "DROP") {
			t.Fatal(stmt, err)
		} else if err != nil {
			stayed()
		}
	}
	if p, hash, _, _, _ := importRow(t, a, 10); p.String == "" || len(hash.String) != 64 || !a.catalogFileExists(p.String) {
		t.Fatalf("%v %v", p, hash)
	}
	if _, err := os.Stat(filepath.Join(src, "a.mp4")); !os.IsNotExist(err) {
		t.Fatal("still there", err)
	}
}

func TestImportInPlaceAndArchive(t *testing.T) {
	a, token := archiveTestApp(t, false)
	// In place: a folder inside the downloads folder.
	inside := filepath.Join(a.downloadsDir, "Old app", "Chat")
	f := writeImportFile(t, inside, "doc.pdf", "pdf-bytes")
	seedImport(a, inside, []importFile{f}, []importMedia{{MessageID: 30, Name: "doc.pdf", Type: "document", Kind: "document", MediaID: "1", Size: 9}})
	if !a.imports.job.InDownloads {
		t.Fatal("folder inside downloads not detected")
	}
	if code, body := importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"in_place","matched":true}`); code != 202 {
		t.Fatalf("in place %d %s", code, body)
	}
	waitImport(t, a)
	if p, _, _, _, _ := importRow(t, a, 30); p.String != "Old app/Chat/doc.pdf" {
		t.Fatalf("in place row %v", p)
	}

	// Archive: a folder inside an archive location keeps file_path NULL.
	drive := t.TempDir()
	loc, err := a.addArchiveLocation(context.Background(), "USB", drive)
	if err != nil {
		t.Fatal(err)
	}
	g := writeImportFile(t, drive, "from-other-app/clip.mp4", "clip-bytes")
	seedImport(a, filepath.Join(drive, "from-other-app"), []importFile{{Rel: "clip.mp4", Name: g.Name, Size: g.Size}}, []importMedia{{MessageID: 31, Name: "clip.mp4", Type: "video", Kind: "document", MediaID: "2", Size: 10}})
	if a.imports.job.ArchiveLocation != loc.ID {
		t.Fatalf("archive location not detected: %+v", a.imports.job)
	}
	if code, body := importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"archive","matched":true}`); code != 202 {
		t.Fatalf("archive %d %s", code, body)
	}
	waitImport(t, a)
	var path, archivePath, location sql.NullString
	if err := a.db.Reader.QueryRow(`SELECT file_path,archive_path,archive_location FROM downloads WHERE message_id=31`).Scan(&path, &archivePath, &location); err != nil {
		t.Fatal(err)
	}
	if path.Valid || archivePath.String != "from-other-app/clip.mp4" || location.String != loc.ID {
		t.Fatalf("archive row path=%v archive=%v loc=%v", path, archivePath, location)
	}
}

func TestImportScanValidation(t *testing.T) {
	a, token := archiveTestApp(t, false)
	for body, want := range map[string]int{
		`{"groupId":"","folder":"/tmp"}`:             400,
		`{"groupId":"-1","folder":"relative/path"}`:  400,
		`{"groupId":"-1","folder":"/no/such/dir/x"}`: 400,
	} {
		if code, out := importReq(t, a, token, "POST", "/api/import/scan", body); code != want {
			t.Fatalf("%s → %d %s", body, code, out)
		}
	}
	if code, _ := importReq(t, a, token, "POST", "/api/import/apply", `{"mode":"copy","matched":true}`); code != 409 {
		t.Fatalf("apply without scan = %d", code)
	}
}
