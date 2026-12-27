package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadMusicTags(t *testing.T) {
	f, err := readMusicTags([]byte(`{"streams":[{"tags":{"title":"Cover (front)"}}],"format":{"duration":"61.5","tags":{"TITLE":" Night \n train ","album_artist":"Various","ARTIST":"Ada","lyrics-eng":"one\r\ntwo"}}}`))
	if err != nil || f.Title != "Night train" || f.Artist != "Ada" || f.DurationMs != 61500 || f.lyrics != "one\ntwo" || !f.HasLyrics {
		t.Fatalf("%+v %v", f, err)
	}
	if f, _ = readMusicTags([]byte(`{"streams":[{"tags":{"title":"In the stream"}}],"format":{}}`)); f.Title != "In the stream" {
		t.Fatalf("%+v", f)
	}
}

func TestMusicIsReadOnce(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	a, err := newConfiguredTestApp(t.Context(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	song := filepath.Join(a.downloadsDir, "Songs", "a.mp3")
	if err := os.MkdirAll(filepath.Dir(song), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=d=2", "-metadata", "title=Two seconds", "-metadata", "artist=Sine", "-y", song).CombinedOutput(); err != nil {
		t.Skipf("no mp3 encoder: %s", out)
	}
	for id, row := range map[int][2]string{1: {"Songs/a.mp3", "audio"}, 2: {"Songs/a.jpg", "photo"}, 3: {"Songs/away.mp3", "audio"}} {
		if _, err := a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,group_name,message_id,file_name,file_path,file_type) VALUES(?,'-1','Songs',?,?,?,?)`, id, id, filepath.Base(row[0]), row[0], row[1]); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(ids string) (int, string) {
		w := httptest.NewRecorder()
		a.handleMusic(w, httptest.NewRequest(http.MethodGet, "/api/music?ids="+ids, nil))
		return w.Code, w.Body.String()
	}
	for range 2 { // the second time without the file
		code, body := ask("1,2,3")
		if code != 200 || !strings.Contains(body, `"title":"Two seconds"`) || !strings.Contains(body, `"artist":"Sine"`) || strings.Contains(body, `"2":`) || !strings.Contains(body, `"3":{}`) {
			t.Fatal(code, body)
		}
		_ = os.Remove(song)
	}
	var kept int
	if err := a.db.Reader.QueryRow(`SELECT COUNT(*) FROM tgdl_music`).Scan(&kept); err != nil || kept != 1 {
		t.Fatal("rows", kept, err)
	}
	if code, _ := ask("x"); code != 400 {
		t.Fatal(code)
	}
	if code, _ := ask(strings.Repeat("1,", 50) + "1"); code != 400 {
		t.Fatal(code)
	}
}
