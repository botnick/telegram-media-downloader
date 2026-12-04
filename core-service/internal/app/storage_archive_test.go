package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func archiveFixture(t *testing.T) (*App, ArchiveLocation) {
	t.Helper()
	a, _ := socketTestApp(t)
	l, err := a.addArchiveLocation(context.Background(), "External", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return a, l
}

func writeDownload(t *testing.T, a *App, id int, rel, content string) {
	t.Helper()
	name := filepath.Join(a.downloadsDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_name,file_path,file_size,file_type) VALUES(?,'-100',?,?,?,?,'images')`,
		id, id, filepath.Base(rel), rel, len(content)); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveMoveServeAndRestore(t *testing.T) {
	a, l := archiveFixture(t)
	ctx := context.Background()
	writeDownload(t, a, 1, "Chat/images/a.jpg", "archived bytes")
	root, err := os.OpenRoot(l.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := a.archiveOne(ctx, l, root, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.drainFileCleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, a, "id=1 AND file_path IS NULL AND archive_location=? AND archive_path='Chat/images/a.jpg'", l.ID) != 1 {
		t.Fatal("entry not archived")
	}
	if _, err := os.Stat(filepath.Join(a.downloadsDir, "Chat/images/a.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original kept: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(l.Path, "Chat/images/a.jpg")); err != nil || string(got) != "archived bytes" {
		t.Fatalf("archive copy=%q %v", got, err)
	}
	f, err := a.openArchived(ctx, "Chat/images/a.jpg")
	if err != nil {
		t.Fatalf("archived file not served: %v", err)
	}
	f.Close()
	// File checks never forget an archived entry.
	if res, err := a.sweepIntegrity(ctx, false, nil); err != nil || res.Pruned != 0 || rowCount(t, a, "id=1") != 1 {
		t.Fatalf("sweep=%+v err=%v", res, err)
	}
	if err := a.removeArchiveLocation(ctx, l.ID); err == nil {
		t.Fatal("removed a location that still holds files")
	}
	downloads, err := os.OpenRoot(a.downloadsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer downloads.Close()
	if err := a.restoreOne(ctx, downloads, 1); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, a, "id=1 AND file_path='Chat/images/a.jpg' AND archive_location IS NULL AND archive_path IS NULL") != 1 {
		t.Fatal("entry not restored")
	}
	if got, err := os.ReadFile(filepath.Join(a.downloadsDir, "Chat/images/a.jpg")); err != nil || string(got) != "archived bytes" {
		t.Fatalf("restored=%q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(l.Path, "Chat/images/a.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("archive copy left after restore: %v", err)
	}
}

func TestArchiveNeverOverwritesADifferentFile(t *testing.T) {
	a, l := archiveFixture(t)
	ctx := context.Background()
	writeDownload(t, a, 1, "Chat/b.jpg", "local")
	if err := os.MkdirAll(filepath.Join(l.Path, "Chat"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Path, "Chat/b.jpg"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, _ := os.OpenRoot(l.Path)
	defer root.Close()
	if err := a.archiveOne(ctx, l, root, 1); !errors.Is(err, errArchiveDestinationTaken) {
		t.Fatalf("err=%v", err)
	}
	if rowCount(t, a, "id=1 AND file_path='Chat/b.jpg' AND archive_location IS NULL") != 1 {
		t.Fatal("entry changed after a refused copy")
	}
	if got, _ := os.ReadFile(filepath.Join(l.Path, "Chat/b.jpg")); string(got) != "other" {
		t.Fatal("existing archive file overwritten")
	}
	if got, _ := os.ReadFile(filepath.Join(a.downloadsDir, "Chat/b.jpg")); string(got) != "local" {
		t.Fatal("original removed")
	}
}

// A file moved into a location by hand keeps its entry: the sweep finds it
// there. While a location is disconnected the sweep forgets nothing.
func TestSweepAdoptsHandMovedFilesAndWaitsForOfflineDrives(t *testing.T) {
	a, l := archiveFixture(t)
	ctx := context.Background()
	writeDownload(t, a, 1, "Chat/c.jpg", "moved by hand")
	writeDownload(t, a, 2, "Chat/d.jpg", "really gone")
	if err := os.MkdirAll(filepath.Join(l.Path, "Chat"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a.downloadsDir, "Chat/c.jpg"), filepath.Join(l.Path, "Chat/c.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(a.downloadsDir, "Chat/d.jpg")); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(l.Path, archiveMarkerName)
	if err := os.Rename(marker, marker+".away"); err != nil {
		t.Fatal(err)
	}
	res, err := a.sweepIntegrity(ctx, false, nil)
	if err != nil || !res.Skipped || res.Reason != "archive_location_offline" || rowCount(t, a, "1=1") != 2 {
		t.Fatalf("offline sweep=%+v err=%v", res, err)
	}
	if err := os.Rename(marker+".away", marker); err != nil {
		t.Fatal(err)
	}
	res, err = a.sweepIntegrity(ctx, false, nil)
	if err != nil || res.Archived != 1 || res.Pruned != 1 {
		t.Fatalf("sweep=%+v err=%v", res, err)
	}
	if rowCount(t, a, "id=1 AND archive_location=? AND archive_path='Chat/c.jpg'", l.ID) != 1 || rowCount(t, a, "id=2") != 0 {
		t.Fatal("hand-moved file not adopted or missing file kept")
	}
}

func TestScanAdoptsHandMovedFiles(t *testing.T) {
	a, l := archiveFixture(t)
	ctx := context.Background()
	writeDownload(t, a, 1, "Chat/e.jpg", "moved")
	writeDownload(t, a, 2, "Chat/f.jpg", "still local")
	if err := os.MkdirAll(filepath.Join(l.Path, "Chat"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a.downloadsDir, "Chat/e.jpg"), filepath.Join(l.Path, "Chat/e.jpg")); err != nil {
		t.Fatal(err)
	}
	// A copy of a file that is still local is not adopted.
	if err := os.WriteFile(filepath.Join(l.Path, "Chat/f.jpg"), []byte("still local"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Chat/e.jpg", "Chat/f.jpg"} {
		info, _ := os.Stat(filepath.Join(l.Path, rel))
		if _, err := a.adoptArchivedFile(ctx, l, rel, info.Size()); err != nil {
			t.Fatal(err)
		}
	}
	if rowCount(t, a, "id=1 AND archive_location=?", l.ID) != 1 || rowCount(t, a, "id=2 AND archive_location IS NULL AND file_path IS NOT NULL") != 1 {
		t.Fatal("scan adopted the wrong entries")
	}
}

func TestArchiveLocationValidation(t *testing.T) {
	a, _ := socketTestApp(t)
	ctx := context.Background()
	for name, path := range map[string]string{"relative": "archive", "missing": filepath.Join(t.TempDir(), "nope"), "downloads": a.downloadsDir, "data": a.dataDir} {
		if name == "downloads" {
			_ = os.MkdirAll(path, 0o700)
		}
		if _, err := a.addArchiveLocation(ctx, "X", path); err == nil {
			t.Errorf("%s path accepted", name)
		}
	}
}

func TestArchiveHTTPMovesAChatAndLibraryShowsStatus(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	writeDownload(t, a, 1, "Chat/images/1.jpg", "one")
	writeDownload(t, a, 2, "Chat/images/2.jpg", "two")
	dir := t.TempDir()
	code, out := call("POST", "/api/archive-locations", fmt.Sprintf(`{"name":"USB","path":%q}`, dir))
	if code != 200 {
		t.Fatalf("add=%d %v", code, out)
	}
	id := out["location"].(map[string]any)["id"].(string)
	if code, out = call("POST", "/api/archive-locations/"+id+"/move", `{"groupId":"-100"}`); code != 202 {
		t.Fatalf("move=%d %v", code, out)
	}
	deadline := time.Now().Add(10 * time.Second)
	for a.archiveJobs.snapshot().Running {
		if time.Now().After(deadline) {
			t.Fatal("archive job did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job := a.archiveJobs.snapshot(); job.Done != 2 || job.Failed != 0 {
		t.Fatalf("job=%+v", job)
	}
	code, out = call("GET", "/api/downloads/-100?limit=10", "")
	files, _ := out["files"].([]any)
	if code != 200 || len(files) != 2 {
		t.Fatalf("library=%d %v", code, out)
	}
	for _, raw := range files {
		f := raw.(map[string]any)
		if f["storage"] != "archived" || f["path"] == "" {
			t.Fatalf("file without archive status: %v", f)
		}
	}
	code, out = call("GET", "/api/archive-locations", "")
	locs := out["locations"].([]any)
	if code != 200 || len(locs) != 1 || locs[0].(map[string]any)["files"].(float64) != 2 || locs[0].(map[string]any)["online"] != true {
		t.Fatalf("locations=%d %v", code, out)
	}
	raw := func(path string) (int, string) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// The chat list still counts archived files.
	if code, body := raw("/api/downloads"); code != 200 || !strings.Contains(body, `"totalFiles":2`) {
		t.Fatalf("chat list=%d %s", code, body)
	}
	// A cached thumbnail of an archived file is served, also while its drive
	// is disconnected.
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type='photo'`); err != nil {
		t.Fatal(err)
	}
	thumbs := filepath.Join(a.dataDir, "thumbs")
	if err := os.MkdirAll(thumbs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbCachePath(thumbs, 1), []byte("RIFF0000WEBPVP8 "), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, archiveMarkerName)); err != nil {
		t.Fatal(err)
	}
	if code, body := raw("/api/thumbs/1"); code != 200 || body != "RIFF0000WEBPVP8 " {
		t.Fatalf("archived thumb=%d %q", code, body)
	}
	if code, _ := raw("/api/thumbs/2"); code != 404 {
		t.Fatalf("thumb rendered from a disconnected drive: %d", code)
	}
}
