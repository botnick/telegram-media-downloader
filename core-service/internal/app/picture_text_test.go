package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ocr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
)

// readerFake reads the width of a picture as its text.
type readerFake struct {
	mu      sync.Mutex
	missing bool
	texts   map[int][]ocr.Line // by width
	shown   []ocr.Shown
	reads   int
	removed bool
	wait    chan struct{} // holds every picture back while it is open
}

func (f *readerFake) Missing(files []modelfile.File) []modelfile.File {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.missing {
		return files
	}
	return nil
}

func (f *readerFake) Fetch(_ context.Context, _ *http.Client, file modelfile.File, progress func(int64)) error {
	progress(file.Size)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.missing = false
	return nil
}
func (f *readerFake) Use(int) {}
func (f *readerFake) Rest()   {}
func (f *readerFake) Remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = true
	return nil
}

func (f *readerFake) Read(ctx context.Context, _ string, img image.Image) ([]ocr.Line, int, int, error) {
	f.mu.Lock()
	f.reads++
	wait := f.wait
	f.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, 0, 0, ctx.Err()
		}
	}
	b := img.Bounds()
	if b.Dx() == 13 {
		return nil, 0, 0, errors.New("unlucky")
	}
	return f.texts[b.Dx()], b.Dx(), b.Dy(), nil
}

func (f *readerFake) Video(_ context.Context, _, _, _ string, _ float64, progress func(float64)) ([]ocr.Shown, error) {
	progress(1)
	return f.shown, nil
}

func (f *readerFake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func pictureFile(t *testing.T, a *App, message, width int, kind string) int64 {
	t.Helper()
	name := fmt.Sprintf("%d.jpg", message)
	rel := "Chat/images/" + name
	path := filepath.Join(a.downloadsDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := jpeg.Encode(out, image.NewGray(image.Rect(0, 0, width, 20)), nil); err != nil {
		t.Fatal(err)
	}
	res, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_type,file_path,file_hash,created_at) VALUES('-100','Chat',?,?,?,?,?,'2026-01-01 00:00:00')`, message, name, kind, rel, fmt.Sprintf("h%d", width))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func pictureStatus(t *testing.T, a *App, token string, id int64) (string, []any) {
	t.Helper()
	code, out := speechCall(t, a, token, "GET", fmt.Sprintf("/api/downloads/%d/picture-text", id), "")
	if code != 200 {
		t.Fatalf("picture text = %d", code)
	}
	lines, _ := out["lines"].([]any)
	return out["status"].(string), lines
}

func TestPictureText(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg, no videos")
	}
	fake := &readerFake{missing: true, texts: map[int][]ocr.Line{
		50: {{Text: "ลดราคาวันนี้เท่านั้น", Also: "ลดราคาวันนีเทานัน", Box: ocr.Box{{X: 5, Y: 2}, {X: 45, Y: 2}, {X: 45, Y: 12}, {X: 5, Y: 12}}}, {Text: "Sale 50%"}},
		60: {{Text: "โรงเรยนหมอนทอง"}}, // a mark is missing
	}, shown: []ocr.Shown{{Line: ocr.Line{Text: "ปรุงรสด้วยน้ำปลา"}, Start: 26000, End: 30000}}}
	real := newPictureReader
	newPictureReader = func(string) pictureReader { return fake }
	defer func() { newPictureReader = real }()
	a, token := archiveTestApp(t, true)
	old := pictureFile(t, a, 1, 50, "photo")
	broken := pictureFile(t, a, 2, 13, "photo")
	video := pictureFile(t, a, 3, 70, "video")

	if code, out := speechCall(t, a, token, "PUT", "/api/picture-text", `{"pack":"klingon"}`); code != 400 || out["code"] != "BAD_PACK" {
		t.Fatalf("a wrong pack: %d %v", code, out)
	}
	if code, _ := speechCall(t, a, token, "POST", fmt.Sprintf("/api/downloads/%d/picture-text", old), `{}`); code != 409 {
		t.Fatalf("read while off: %d", code)
	}
	code, out := speechCall(t, a, token, "PUT", "/api/picture-text", `{"pack":"th-en","auto":true}`)
	if code != 200 || out["pack"] != "th-en" || out["leftPhotos"] != 2.0 || out["leftVideos"] != 1.0 {
		t.Fatalf("switched on: %d %v", code, out)
	}
	fresh := pictureFile(t, a, 4, 60, "photo")
	copied := pictureFile(t, a, 5, 60, "photo")
	a.pictureText.poke()
	waitSpeech(t, "new files", func() bool {
		x, _ := pictureStatus(t, a, token, fresh)
		y, _ := pictureStatus(t, a, token, copied)
		return x == "done" && y == "done"
	})
	if s, _ := pictureStatus(t, a, token, old); s != "none" || fake.count() != 1 {
		t.Fatalf("an older file is %s after %d pictures", s, fake.count())
	}
	if code, _ := speechCall(t, a, token, "POST", "/api/picture-text/existing", `{"run":true}`); code != 200 {
		t.Fatalf("older files: %d", code)
	}
	waitSpeech(t, "older files", func() bool {
		_, out := speechCall(t, a, token, "GET", "/api/picture-text", "")
		return out["existing"] == false
	})
	if s, lines := pictureStatus(t, a, token, old); s != "done" || len(lines) != 2 || fmt.Sprint(lines[0].(map[string]any)["b"]) != "[100 100 900 100 900 600 100 600]" {
		t.Errorf("the older photo: %s %v", s, lines)
	}
	if s, _ := pictureStatus(t, a, token, broken); s != "failed" {
		t.Errorf("the broken photo: %s", s)
	}
	if s, lines := pictureStatus(t, a, token, video); s != "done" || lines[0].(map[string]any)["s"] != 26000.0 {
		t.Errorf("the video: %s %v", s, lines)
	}

	search := func(q string) (found []string) {
		_, out := speechCall(t, a, token, "GET", "/api/messages/search?q="+url.QueryEscape(q), "")
		for _, m := range out["messages"].([]any) {
			m := m.(map[string]any)
			found = append(found, fmt.Sprintf("%v %v %v", m["fileId"], m["picture"], m["at"]))
		}
		return found
	}
	library := func(q string) (found []string) {
		_, out := speechCall(t, a, token, "GET", "/api/downloads/search?q="+url.QueryEscape(q), "")
		files, _ := out["files"].([]any)
		for _, m := range files {
			found = append(found, fmt.Sprint(m.(map[string]any)["id"]))
		}
		return found
	}
	for q, want := range map[string][]string{
		"น้ำปลา":          {fmt.Sprintf("%d true 26000", video)},
		"sale วันนี้":     {fmt.Sprintf("%d true <nil>", old)},
		"โรงเรียนหมอนทอง": {fmt.Sprintf("%d true <nil>", copied), fmt.Sprintf("%d true <nil>", fresh)},
		"50":         {fmt.Sprintf("%d true <nil>", old)},
		"ไม่มีคำนี้": nil,
	} {
		if got := search(q); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("search %q: %v, want %v", q, got, want)
		}
		if got := library(q); len(got) != len(want) {
			t.Errorf("library %q: %v, want %v", q, got, want)
		}
	}
	// Page after page finds the same as all at once.
	seen, next := "", ""
	for range 5 {
		_, out := speechCall(t, a, token, "GET", "/api/messages/search?limit=1&q="+url.QueryEscape("โรงเรียน")+"&before="+next, "")
		for _, m := range out["messages"].([]any) {
			seen += fmt.Sprint(m.(map[string]any)["fileId"], " ")
		}
		if next, _ = out["next"].(string); next == "" {
			break
		}
	}
	if want := fmt.Sprint(copied, " ", fresh, " "); seen != want {
		t.Errorf("pages: %s, want %s", seen, want)
	}

	// Deleting a text takes it out of the search and keeps it from coming back.
	if code, _ := speechCall(t, a, token, "DELETE", fmt.Sprintf("/api/downloads/%d/picture-text", old), ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if got := search("sale"); got != nil {
		t.Errorf("found after deleting: %v", got)
	}

	// A file being read can be cancelled.
	fake.mu.Lock()
	fake.wait = make(chan struct{})
	fake.mu.Unlock()
	if code, _ := speechCall(t, a, token, "POST", fmt.Sprintf("/api/downloads/%d/picture-text", fresh), `{}`); code != 200 {
		t.Fatalf("again: %d", code)
	}
	waitSpeech(t, "running", func() bool { s, _ := pictureStatus(t, a, token, fresh); return s == "running" })
	if code, _ := speechCall(t, a, token, "DELETE", fmt.Sprintf("/api/downloads/%d/picture-text", fresh), ""); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	waitSpeech(t, "the text from before", func() bool {
		s, lines := pictureStatus(t, a, token, fresh)
		return s == "done" && len(lines) == 1
	})

	if code, out := speechCall(t, a, token, "DELETE", "/api/picture-text", ""); code != 200 || out["pack"] != "" {
		t.Fatalf("off: %d %v", code, out)
	}
	waitSpeech(t, "models deleted", func() bool { fake.mu.Lock(); defer fake.mu.Unlock(); return fake.removed })
	if got := search("โรงเรียน"); len(got) != 2 {
		t.Errorf("texts are gone after switching off: %v", got)
	}
	if _, err := a.db.Writer.Exec(`DELETE FROM downloads WHERE id=?`, fresh); err != nil {
		t.Fatal(err)
	}
	if got := search("โรงเรียน"); len(got) != 1 {
		t.Errorf("a deleted file is still found: %v", got)
	}
}

// What an earlier version read is read again when somebody asks for the older
// files, and is kept when that fails. Deleted texts stay deleted.
func TestPictureTextAgain(t *testing.T) {
	fake := &readerFake{texts: map[int][]ocr.Line{50: {{Text: "Привет, мир"}}}}
	real := newPictureReader
	newPictureReader = func(string) pictureReader { return fake }
	defer func() { newPictureReader = real }()
	a, token := archiveTestApp(t, true)
	old, broken, removed := pictureFile(t, a, 1, 50, "photo"), pictureFile(t, a, 2, 13, "photo"), pictureFile(t, a, 3, 50, "photo")
	put := func(id int64, status, text string) {
		t.Helper()
		if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_picture_texts(download_id,status,date,text,folded,lines,model,error,updated_at) VALUES(?,?,1,?,?,?,'built-in/all','',1)`,
			id, status, text, text, `[{"t":"`+text+`"}]`); err != nil {
			t.Fatal(err)
		}
	}
	put(old, speechDone, "Npnbet")
	put(broken, speechDone, "Mnp")
	put(removed, speechRemoved, "")
	left := func(pack string) string {
		t.Helper()
		code, out := speechCall(t, a, token, "PUT", "/api/picture-text", `{"pack":"`+pack+`"}`)
		if code != 200 {
			t.Fatalf("switch on: %d %v", code, out)
		}
		return fmt.Sprint(out["again"], out["leftPhotos"])
	}
	if got := left("th-en"); got != "0 0" {
		t.Errorf("Thai and English: %s", got)
	}
	if got := left("all"); got != "2 0" {
		t.Errorf("every script: %s", got)
	}
	if code, _ := speechCall(t, a, token, "POST", "/api/picture-text/existing", `{"run":true}`); code != 200 {
		t.Fatalf("older files: %d", code)
	}
	var out map[string]any
	waitSpeech(t, "reading again", func() bool {
		_, out = speechCall(t, a, token, "GET", "/api/picture-text", "")
		return out["existing"] == false
	})
	if out["again"] != 0.0 || out["failed"] != 0.0 || fake.count() != 2 {
		t.Errorf("after it: %v, %d pictures", out, fake.count())
	}
	for id, want := range map[int64]string{old: "done Привет, мир", broken: "done Mnp", removed: "none "} {
		status, lines := pictureStatus(t, a, token, id)
		text := ""
		if len(lines) > 0 {
			text = lines[0].(map[string]any)["t"].(string)
		}
		if got := status + " " + text; got != want {
			t.Errorf("file %d: %q, want %q", id, got, want)
		}
	}
}

func TestUpright(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.White) // where the first place ends up
	for turn, want := range map[int]image.Point{1: {0, 0}, 2: {2, 0}, 3: {2, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2}} {
		out := upright(img, turn)
		if r, _, _, _ := out.At(want.X, want.Y).RGBA(); r != 0xffff {
			t.Errorf("turn %d: not at %v", turn, want)
		}
	}
	exif := "\xff\xd8\xff\xe1\x00\x22Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00"
	if got := exifTurn([]byte(exif)); got != 6 {
		t.Errorf("turn %d, want 6", got)
	}
	for _, head := range []string{"", "Exif\x00\x00", strings.Replace(exif, "\x00\x00\x00\x08", "\xff\xff\xff\xff", 1), exif[:30]} {
		if got := exifTurn([]byte(head)); got != 1 {
			t.Errorf("%q: %d", head, got)
		}
	}
}

func TestOpenPicture(t *testing.T) {
	dir := t.TempDir()
	if _, err := openPicture(t.Context(), filepath.Join(dir, "none.jpg"), ""); !errors.Is(err, errSpeechMissing) {
		t.Errorf("no file: %v", err)
	}
	path := filepath.Join(dir, "x.heic")
	if err := os.WriteFile(path, []byte("no picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, ffmpeg := range []string{"", seekbar.FFmpegPath()} {
		if _, err := openPicture(ctx, path, ffmpeg); err == nil {
			t.Errorf("%q opened it", ffmpeg)
		}
	}
}
