package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/webassets"
)

type sharedAlbumTest struct {
	*testing.T
	a     *App
	admin *http.Cookie
}

func newSharedAlbumTest(t *testing.T) *sharedAlbumTest {
	public, err := fs.Sub(webassets.FS, "public")
	if err != nil {
		t.Fatal(err)
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), Static: public})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	s := &sharedAlbumTest{t, a, &http.Cookie{Name: "tg_dl_session", Value: token}}
	for i, f := range [][2]string{{"one.jpg", "photo"}, {"two.mp4", "video"}, {"page.html", "document"}, {"other.jpg", "photo"}} {
		s.file(i+1, f[0], f[1])
	}
	return s
}

func (s *sharedAlbumTest) file(id int, name, kind string) {
	s.Helper()
	if err := os.MkdirAll(filepath.Join(s.a.dataDir, "downloads", "chat"), 0o700); err != nil {
		s.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.a.dataDir, "downloads", "chat", name), []byte("bytes of "+name), 0o600); err != nil {
		s.Fatal(err)
	}
	if _, err := s.a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,group_name,message_id,file_path,file_name,file_type,file_size,caption) VALUES(?,'1','Secret chat',?,?,?,?,?,'secret caption')`,
		id, id, "chat/"+name, name, kind, len("bytes of "+name)); err != nil {
		s.Fatal(err)
	}
}

func (s *sharedAlbumTest) do(method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.a.Handler().ServeHTTP(w, r)
	return w
}

func (s *sharedAlbumTest) json(want int, method, path, body string, cookies ...*http.Cookie) map[string]any {
	s.Helper()
	w := s.do(method, path, body, cookies...)
	if w.Code != want {
		s.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		s.Fatal(err)
	}
	return out
}

func (s *sharedAlbumTest) album(body string) int64 {
	return int64(s.json(200, "POST", "/api/albums", body, s.admin)["id"].(float64))
}

func (s *sharedAlbumTest) share(album int64, more string) (id, path string) {
	s.Helper()
	link := s.json(200, "POST", "/api/share/links", fmt.Sprintf(`{"albumId":%d%s}`, album, more), s.admin)["link"].(map[string]any)
	u, err := url.Parse(link["url"].(string))
	if err != nil {
		s.Fatal(err)
	}
	return link["id"].(string), u.Path
}

func TestSharedAlbumShowsOnlyItsFiles(t *testing.T) {
	s := newSharedAlbumTest(t)
	id, link := s.share(s.album(`{"name":"Trip","ids":[1,2,3]}`), `,"label":"for Ann"`)

	if w := s.do("GET", link, ""); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("page: %d %v", w.Code, w.Header())
	}
	w := s.do("GET", link+"/files", "")
	if w.Code != 200 || strings.Contains(strings.ToLower(w.Body.String()), "secret") || strings.Contains(w.Body.String(), "chat") {
		t.Fatalf("files tell where they came from: %d %s", w.Code, w.Body)
	}
	var list struct {
		Name  string
		Total int
		Bytes int
		Files []map[string]any
	}
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Name != "Trip" || list.Total != 3 || len(list.Files) != 3 || list.Bytes != len("bytes of one.jpgbytes of two.mp4bytes of page.html") {
		t.Fatalf("files: %s", w.Body)
	}
	if w := s.do("GET", link+"/file/1", ""); w.Code != 200 || w.Body.String() != "bytes of one.jpg" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("file: %d %v", w.Code, w.Header())
	}
	if w := s.do("GET", link+"/file/3", ""); !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("a web page opens in place: %v", w.Header())
	}
	// Not in the album, whatever the visitor writes behind it.
	for _, path := range []string{"/file/4", "/thumb/4", "/file/4?album=0&file=4", "/file/4?gone=0&include=all"} {
		if w := s.do("GET", link+path, ""); w.Code != 404 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	if w := s.do("GET", link+"/files?file=4&album=9&tag=x&q=other", ""); w.Code != 200 || strings.Contains(w.Body.String(), "other.jpg") {
		t.Fatalf("widened: %s", w.Body)
	}
	if got := s.json(403, "GET", link[:len(link)-1]+"_/files", "")["code"]; got != "bad_sig" {
		t.Fatal(got)
	}

	listed := s.json(200, "GET", "/api/share/links?q=ann", "", s.admin)
	row := listed["links"].([]any)[0].(map[string]any)
	if listed["total"] != 1.0 || row["id"] != id || row["fileName"] != "Trip" || row["accessCount"] != 2.0 || row["password"] != false {
		t.Fatalf("list: %v", listed)
	}
	if w := s.do("DELETE", "/api/share/links/"+id, "", s.admin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/files", "/file/1", "/thumb/1", "/zip"} {
		if got := s.json(403, "GET", link+path, "")["code"]; got != "revoked" {
			t.Fatal(path, got)
		}
	}
}

func TestSharedAlbumPlayableCopy(t *testing.T) {
	ffmpeg := seekbar.FFmpegPath()
	if ffmpeg == "" || seekbar.FFprobePath() == "" {
		t.Skip("no ffmpeg here")
	}
	s := newSharedAlbumTest(t)
	s.file(5, "elsewhere.mp4", "video")
	old := filepath.Join(s.a.dataDir, "downloads", "chat", "two.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=10:duration=1", "-c:v", "mpeg4", old).CombinedOutput(); err != nil {
		t.Skipf("this ffmpeg cannot make the video: %s", out)
	}
	id, link := s.share(s.album(`{"name":"Trip","ids":[1,2]}`), "")
	for _, path := range []string{"/playable/1", "/playable/5", "/playable/5/file", "/playable/2/file"} {
		if w := s.do("GET", link+path, ""); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	var said map[string]any
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if said = s.json(200, "GET", link+"/playable/2", ""); said["state"] != playableWorking {
			break
		}
	}
	if said["state"] != playableReady || said["url"] != nil {
		t.Fatalf("the copy: %v", said)
	}
	if w := s.do("GET", link+"/playable/2/file", ""); w.Code != 200 || w.Header().Get("Content-Type") != "video/mp4" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("the copy's file: %d %v", w.Code, w.Header())
	}
	// A copy of a video outside the album stays there.
	if err := os.WriteFile(s.a.playablePath(5), []byte("copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := s.do("GET", link+"/playable/5/file", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := s.do("DELETE", "/api/share/links/"+id, "", s.admin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/playable/2", "/playable/2/file"} {
		if got := s.json(403, "GET", link+path, "")["code"]; got != "revoked" {
			t.Fatal(path, got)
		}
	}
}

func TestSharedAlbumNewFiles(t *testing.T) {
	s := newSharedAlbumTest(t)
	hand, search := s.album(`{"name":"Hand","ids":[1]}`), s.album(`{"name":"Search","search":{"type":"images"}}`)
	_, handStill := s.share(hand, "")
	_, handLive := s.share(hand, `,"live":true`)
	_, searchStill := s.share(search, "")
	_, searchLive := s.share(search, `,"live":true`)
	time.Sleep(3 * time.Millisecond)
	s.file(5, "new.jpg", "photo")
	s.json(200, "POST", fmt.Sprintf("/api/albums/%d/files", hand), `{"ids":[4,5]}`, s.admin)
	for link, want := range map[string]float64{handStill: 1, handLive: 3, searchStill: 2, searchLive: 3} {
		if got := s.json(200, "GET", link+"/files", "")["total"]; got != want {
			t.Errorf("%s: %v files, want %v", link, got, want)
		}
	}
	if w := s.do("GET", searchStill+"/file/5", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := s.do("GET", searchLive+"/file/5", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestSharedAlbumPassword(t *testing.T) {
	s := newSharedAlbumTest(t)
	album := s.album(`{"name":"Private","ids":[1]}`)
	if got := s.json(400, "POST", "/api/share/links", fmt.Sprintf(`{"albumId":%d,"password":"abc"}`, album), s.admin)["code"]; got != "SHORT_PASSWORD" {
		t.Fatal(got)
	}
	_, link := s.share(album, `,"password":"open sesame"`)
	_, other := s.share(album, `,"password":"another"`)
	for _, path := range []string{"/files", "/file/1", "/thumb/1", "/zip"} {
		body := s.do("GET", link+path, "").Body.String()
		if !strings.Contains(body, `"password"`) || strings.Contains(body, "Private") {
			t.Fatalf("%s: %s", path, body)
		}
	}
	w := s.do("POST", link+"/unlock", `{"password":"open sesame"}`)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code, w.Header())
	}
	key := w.Result().Cookies()[0]
	if !key.HttpOnly || key.Path != link {
		t.Fatalf("%+v", key)
	}
	if got := s.json(200, "GET", link+"/files", "", key)["name"]; got != "Private" {
		t.Fatal(got)
	}
	forged := &http.Cookie{Name: strings.Replace(key.Name, "1", "2", 1), Value: key.Value}
	s.json(403, "GET", other+"/files", "", forged)
	for i := range 11 {
		w := s.do("POST", link+"/unlock", `{"password":"wrong"}`)
		if want := map[bool]int{true: 401, false: 429}[i < 10]; w.Code != want {
			t.Fatalf("try %d: %d", i, w.Code)
		}
	}
}

func TestSharedAlbumZip(t *testing.T) {
	s := newSharedAlbumTest(t)
	s.file(5, "gone.jpg", "photo")
	if err := os.Remove(filepath.Join(s.a.dataDir, "downloads", "chat", "gone.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.a.dataDir, "downloads", "two"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.a.dataDir, "downloads", "two", "one.jpg"), []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_path,file_name,file_type,file_size) VALUES(6,'1',6,'two/one.jpg','one.jpg','photo',6)`); err != nil {
		t.Fatal(err)
	}
	_, link := s.share(s.album(`{"name":"Sum: mer","ids":[1,2,5,6]}`), "")
	w := s.do("GET", link+"/zip", "")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "Sum_ mer.zip") {
		t.Fatal(w.Code, w.Header())
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		got[f.Name] = string(data)
	}
	if len(got) != 4 || got["two.mp4"] != "bytes of two.mp4" || got["missing.txt"] != "gone.jpg\r\n" || got["one.jpg"] == got["one (1).jpg"] {
		t.Fatalf("%v", got)
	}
}
