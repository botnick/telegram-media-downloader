package app

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/looks"
)

func similarCall(t *testing.T, a *App, token, method, path, body string, want int) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, "/api/maintenance/similar"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://example.com")
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != want {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return out
}

// similarIDs is the message number of every file in the groups.
func similarIDs(t *testing.T, a *App, sets map[string]any) string {
	t.Helper()
	var out [][]int
	for _, set := range sets["sets"].([]any) {
		var group []int
		for _, f := range set.(map[string]any)["files"].([]any) {
			var message int
			if err := a.db.Reader.QueryRow(`SELECT message_id FROM downloads WHERE id=?`, f.(map[string]any)["id"]).Scan(&message); err != nil {
				t.Fatal(err)
			}
			group = append(group, message)
		}
		out = append(out, group)
	}
	return fmt.Sprint(out)
}

func similarRow(t *testing.T, a *App, message, size, width int, print looks.Print) int64 {
	t.Helper()
	name := fmt.Sprintf("s%d.jpg", message)
	writeDownload(t, a, message, "x/"+name, strings.Repeat("a", size)+name)
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_size=?, file_type='photo' WHERE message_id=?`, size, message); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := a.db.Reader.QueryRow(`SELECT id FROM downloads WHERE message_id=?`, message).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_looks(download_id,prints,width,height) VALUES(?,?,?,?)`, id, print.Append(nil), width, width); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSimilarKeepsTheBestAndForgetsTheRest(t *testing.T) {
	a, token := archiveTestApp(t, false)
	dog, cat := looks.Print{1, 2, 3, 4}, looks.Print{^uint64(0), 0, ^uint64(0), 0}
	small := similarRow(t, a, 1, 100, 640, dog)
	best := similarRow(t, a, 2, 900, 1600, looks.Print{1, 2, 3, 7})
	marked := similarRow(t, a, 3, 300, 1280, looks.Print{1, 2, 3, 4 ^ 0xffffffffff}) // 40 off
	c1 := similarRow(t, a, 4, 50, 640, cat)
	c2 := similarRow(t, a, 5, 40, 640, cat)
	same1 := similarRow(t, a, 6, 70, 640, looks.Print{0, ^uint64(0), 0, ^uint64(0)})
	same2 := similarRow(t, a, 7, 70, 640, looks.Print{0, ^uint64(0), 0, ^uint64(0)})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Writer.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// The same bytes twice belong to the exact duplicates.
	exec(`UPDATE downloads SET file_hash='h' WHERE id IN (?,?)`, same1, same2)
	exec(`UPDATE downloads SET file_hash='s'||id WHERE id NOT IN (?,?)`, same1, same2)
	// A second message with the same small file goes with it.
	exec(`INSERT INTO downloads(group_id,message_id,file_name,file_path,file_size,file_type) SELECT group_id,99,file_name,file_path,file_size,file_type FROM downloads WHERE id=?`, small)
	exec(`UPDATE downloads SET pinned=1, caption='ริมทะเล' WHERE id=?`, small)

	sets := similarCall(t, a, token, "GET", "/sets", "", 200)
	if got := similarIDs(t, a, sets); got != "[[2 1] [4 5]]" || sets["frees"].(float64) != 140 || sets["extra"].(float64) != 2 {
		t.Fatalf("groups %s %v", got, sets)
	}
	if got := similarIDs(t, a, similarCall(t, a, token, "GET", "/sets?near=1", "", 200)); got != "[[2 3 1] [4 5]]" {
		t.Fatalf("near groups %s", got)
	}

	similarCall(t, a, token, "POST", "/apart", fmt.Sprintf(`{"ids":[%d,%d]}`, c2, c1), 200)
	if got := similarIDs(t, a, similarCall(t, a, token, "GET", "/sets", "", 200)); got != "[[2 1]]" {
		t.Fatalf("after telling apart %s", got)
	}

	similarCall(t, a, token, "POST", "/keep", fmt.Sprintf(`{"groups":[{"keep":%d,"remove":[%d]},{"keep":%d,"remove":[%d]}]}`, best, small, small, c1), 400)
	// Without the file to keep, nothing goes.
	path := filepath.Join(a.downloadsDir, "x", "s2.jpg")
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	keep := fmt.Sprintf(`{"groups":[{"keep":%d,"remove":[%d,%d]}]}`, best, small, marked)
	similarCall(t, a, token, "POST", "/keep", keep, 409)
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	if n := similarCall(t, a, token, "POST", "/keep", keep, 200)["files"]; n != 3.0 {
		t.Fatalf("deleting %v rows", n)
	}
	a.dedupWG.Wait()
	for _, name := range []string{"s1.jpg", "s3.jpg"} {
		if _, err := os.Stat(filepath.Join(a.downloadsDir, "x", name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
	var pinned bool
	var caption string
	var rows, left int
	if err := a.db.Reader.QueryRow(`SELECT pinned,caption,(SELECT COUNT(*) FROM downloads),(SELECT COUNT(*) FROM tgdl_looks) FROM downloads WHERE id=?`, best).Scan(&pinned, &caption, &rows, &left); err != nil {
		t.Fatal(err)
	}
	if !pinned || caption != "ริมทะเล" || rows != 5 || left != 5 {
		t.Fatalf("kept: pinned %v, caption %q, %d rows, %d fingerprints", pinned, caption, rows, left)
	}
}

func TestSimilarScan(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	a, token := archiveTestApp(t, false)
	draw := func(message int, name string, seed, width, quality int) {
		writeDownload(t, a, message, "x/"+name, "x")
		f, err := os.Create(filepath.Join(a.downloadsDir, "x", name))
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, width, width*3/4))
		for y := range width * 3 / 4 {
			for x := range width {
				img.Set(x, y, color.Gray{uint8((x*8/width*seed + y*6*4/(width*3)*(seed+5)) * 37)})
			}
		}
		if err := jpeg.Encode(f, img, &jpeg.Options{Quality: quality}); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	draw(1, "a.jpg", 3, 400, 50)
	draw(2, "a-big.jpg", 3, 1200, 90)
	draw(3, "b.jpg", 11, 800, 90)
	writeDownload(t, a, 4, "x/broken.jpg", "not a picture")
	writeDownload(t, a, 5, "x/gone.jpg", "x")
	os.Remove(filepath.Join(a.downloadsDir, "x", "gone.jpg"))
	for id, source := range map[int]string{6: "testsrc=s=640x360:d=4:r=10", 7: "testsrc=s=320x180:d=4:r=25", 8: "mandelbrot=s=320x180:r=10"} {
		writeDownload(t, a, id, fmt.Sprintf("x/v%d.mp4", id), "x")
		if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", source, "-t", "4", "-pix_fmt", "yuv420p", filepath.Join(a.downloadsDir, "x", fmt.Sprintf("v%d.mp4", id))).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type=CASE WHEN file_name LIKE '%.mp4' THEN 'video' ELSE 'photo' END, file_size=message_id`); err != nil {
		t.Fatal(err)
	}
	scan := func() map[string]any {
		t.Helper()
		similarCall(t, a, token, "POST", "/scan", "{}", 200)
		for range 600 {
			status := similarCall(t, a, token, "GET", "", "", 200)
			if status["scan"].(map[string]any)["running"] == false {
				return status
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the scan did not end")
		return nil
	}
	status := scan()
	// Only the file that is not there is left for another time.
	if s := status["scan"].(map[string]any); s["done"] != 8.0 || s["skipped"] != 2.0 || s["error"] != nil || status["left"] != 1.0 || status["files"] != 8.0 {
		t.Fatalf("status %v", status)
	}
	sets := similarCall(t, a, token, "GET", "/sets", "", 200)
	if got := similarIDs(t, a, sets); got != "[[6 7] [2 1]]" && got != "[[2 1] [6 7]]" {
		t.Fatalf("groups %s", got)
	}
	if status := scan(); status["scan"].(map[string]any)["total"] != 1.0 {
		t.Fatalf("the second scan looked again: %v", status)
	}
}

// Deleting more than one batch at once used to fail.
func TestDedupDeleteTakesThousands(t *testing.T) {
	a, token := archiveTestApp(t, false)
	if _, err := a.db.Writer.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2300)
		INSERT INTO downloads(group_id,message_id,file_name,file_path,file_type) SELECT '-1',i,'f'||i,'x/f'||i,'photo' FROM n`); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	r := httptest.NewRequest("POST", "/api/maintenance/dedup/delete", strings.NewReader(`{"ids":[`+strings.Join(ids, ",")+`]}`))
	r.Header.Set("Origin", "http://example.com")
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 200 || rowCount(t, a, "1=1") != 1100 {
		t.Fatalf("%d %s, %d rows left", w.Code, w.Body, rowCount(t, a, "1=1"))
	}
}
