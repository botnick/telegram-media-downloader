package app

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
	"github.com/botnick/telegram-media-downloader/core-service/internal/sight"
)

// viewerFake sees the width of a picture: one thing for each number.
type viewerFake struct {
	mu   sync.Mutex
	seen int
}

func thing(n int) []float32 {
	v := make([]float32, sight.Size)
	v[n] = 1
	return v
}

func (f *viewerFake) Missing([]modelfile.File) []modelfile.File { return nil }
func (f *viewerFake) Fetch(context.Context, *http.Client, modelfile.File, func(int64)) error {
	return nil
}
func (f *viewerFake) Use(int)       {}
func (f *viewerFake) Rest()         {}
func (f *viewerFake) Remove() error { return nil }
func (f *viewerFake) Picture(img image.Image) ([]float32, error) {
	f.mu.Lock()
	f.seen++
	f.mu.Unlock()
	return thing(img.Bounds().Dx()), nil
}
func (f *viewerFake) Words(text string) ([]float32, error) {
	n := 0
	_, _ = fmt.Sscanf(text, "thing %d", &n)
	return thing(n), nil
}
func (f *viewerFake) Video(context.Context, string, string, float64, func(float64)) ([]sight.Moment, error) {
	return []sight.Moment{{At: 0, Vector: thing(1)}, {At: 7000, Vector: thing(20)}}, nil
}

func TestSearchByPicture(t *testing.T) {
	fake := &viewerFake{}
	real := newPictureViewer
	newPictureViewer = func(string) pictureViewer { return fake }
	defer func() { newPictureViewer = real }()
	a, token := hookTestApp(t)
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	pictureFile(t, a, 1, 20, "photo")
	pictureFile(t, a, 2, 30, "photo")
	pictureFile(t, a, 3, 40, "photo")
	trashExec(t, a, `UPDATE downloads SET file_name='thing 20.jpg' WHERE id=3`)
	writeDownload(t, a, 4, "x/v.mp4", "v")
	trashExec(t, a, `UPDATE downloads SET file_type='video',file_name='v.mp4' WHERE id=4`)
	a.pictureSearch.ffmpeg = func() string { return "ffmpeg" }

	found := func(path string) (string, []any) {
		t.Helper()
		files := call("GET", path, "", 200)["files"].([]any)
		var ids []string
		for _, f := range files {
			one := f.(map[string]any)
			id := fmt.Sprint(one["id"])
			if one["shown"] == true {
				id += "*"
			}
			ids = append(ids, id)
		}
		return strings.Join(ids, " "), files
	}
	if got, _ := found("/api/downloads/search?q=thing+20"); got != "3" {
		t.Errorf("off: %s", got)
	}
	if view := call("PUT", "/api/picture-search", `{"pack":"standard","auto":true}`, 200); view["ready"] != true || view["leftPhotos"] != 3.0 {
		t.Fatalf("%v", view)
	}
	call("PUT", "/api/picture-search", `{"pack":"other"}`, 400)
	call("POST", "/api/picture-search/existing", `{"run":true}`, 200)
	for start := time.Now(); trashText(t, a, `SELECT COUNT(*) FROM tgdl_sights WHERE status='done'`) != "4"; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal(trashText(t, a, `SELECT download_id||status||error FROM tgdl_sights`))
		}
	}
	// The words first, then what shows it; a video from the right moment on.
	got, files := found("/api/downloads/search?q=thing+20")
	if got != "3 4* 1*" && got != "3 1* 4*" {
		t.Errorf("%s", got)
	}
	for _, f := range files {
		if one := f.(map[string]any); one["id"] == 4.0 && one["shownAt"] != 7000.0 {
			t.Errorf("%v", one["shownAt"])
		}
	}
	// Parts of other words are no reason to come first, one word alone may be.
	trashExec(t, a, `UPDATE downloads SET caption='Education, nothing 20 people need' WHERE id=2`)
	trashExec(t, a, `UPDATE downloads SET caption='Something 20 thingies' WHERE id=1`)
	if got, _ := found("/api/downloads/search?q=thing+20"); got != "1 3 4*" && got != "3 1 4*" {
		t.Errorf("parts of words: %s", got)
	}
	if got, _ := found("/api/downloads/search?q=ducation"); !strings.Contains(got, "2") {
		t.Errorf("part of one word: %s", got)
	}
	// A picture that shows it goes before one that only has the words on it.
	trashExec(t, a, `INSERT OR REPLACE INTO tgdl_picture_texts(download_id,status,text,folded,updated_at) VALUES(2,'done','other thing 20','other thing 20',1)`)
	trashExec(t, a, `UPDATE downloads SET caption=''`)
	if got, _ := found("/api/downloads/search?q=thing+20"); got != "3 4* 1* 2*" && got != "3 1* 4* 2*" {
		t.Errorf("words on a picture: %s", got)
	}
	trashExec(t, a, `DELETE FROM tgdl_picture_texts`)
	trashExec(t, a, `UPDATE downloads SET caption=''`)
	if got, _ := found("/api/downloads/search?q=thing+20&type=images"); got != "3 1*" {
		t.Errorf("photos only: %s", got)
	}
	if got, _ := found("/api/downloads/search?q=thing+20&limit=1&page=2&type=images"); got != "1*" {
		t.Errorf("second page: %s", got)
	}
	if got, _ := found("/api/downloads/search?q=thing+99"); got != "" {
		t.Errorf("nothing shows it: %s", got)
	}
	if got, _ := found("/api/downloads/all?like=1"); got != "4*" {
		t.Errorf("like the first: %s", got)
	}
	// One that came since is looked at when somebody asks.
	call("PUT", "/api/picture-search", `{"auto":false}`, 200)
	pictureFile(t, a, 5, 30, "photo")
	if got, _ := found("/api/downloads/all?like=5"); got != "2*" {
		t.Errorf("like the new one: %s", got)
	}
	call("GET", "/api/downloads/all?like=77", "", 409)
	call("DELETE", "/api/picture-search", "", 200)
	if got, _ := found("/api/downloads/search?q=thing+20"); got != "3" {
		t.Errorf("off again: %s", got)
	}
}
