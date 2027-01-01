package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
)

func TestPlayableCopies(t *testing.T) {
	ffmpeg := seekbar.FFmpegPath()
	if ffmpeg == "" || seekbar.FFprobePath() == "" {
		t.Skip("no ffmpeg here")
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	video := []string{"-f", "lavfi", "-i", "testsrc=size=321x181:rate=10:duration=2"}
	sound := []string{"-f", "lavfi", "-i", "sine=duration=2"}
	// name → how it is made; IDs 1, 2, 3 …
	files := []struct {
		name string
		args []string
	}{
		{"old.mp4", append(append(slices.Clone(video), sound...), "-c:v", "mpeg4", "-c:a", "aac")},
		{"fine.mp4", append(slices.Clone(video), "-vf", "scale=320:180", "-c:v", "libx264", "-pix_fmt", "yuv420p")},
		{"box.mkv", append(append(slices.Clone(video), sound...), "-vf", "scale=320:180", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "ac3")},
		{"sound.mp4", append(slices.Clone(sound), "-c:a", "aac")},
		{"broken.mp4", nil},
	}
	for i, f := range files {
		path := filepath.Join(a.downloadsDir, f.name)
		if f.args == nil {
			if err := os.WriteFile(path, []byte("not a video"), 0o600); err != nil {
				t.Fatal(err)
			}
		} else if out, err := exec.Command(ffmpeg, append(append([]string{"-v", "error", "-y"}, f.args...), path)...).CombinedOutput(); err != nil {
			t.Skipf("this ffmpeg cannot make %s: %s", f.name, out)
		}
		if _, err := a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_name,file_path,file_type,file_size,status) VALUES(?,'-1',?,?,?,'video',1,'completed')`, i+1, i+1, f.name, f.name); err != nil {
			t.Fatal(err)
		}
	}
	type answer struct {
		State, Reason, URL string
	}
	ask := func(id int) (said answer) {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			w := requestPurge(a, token, "GET", fmt.Sprintf("/api/playable/%d", id), "")
			if w.Code != 200 {
				t.Fatalf("file %d: %d %s", id, w.Code, w.Body)
			}
			said = answer{}
			if err := json.Unmarshal(w.Body.Bytes(), &said); err != nil {
				t.Fatal(err)
			}
			if said.State != playableWorking {
				return said
			}
		}
		t.Fatalf("file %d: still working", id)
		return
	}
	for id, reason := range map[int]string{2: playableFine, 4: playableNoPicture, 5: playableFailed} {
		if said := ask(id); said.State != playableNo || said.Reason != reason {
			t.Errorf("%s: %+v", files[id-1].name, said)
		}
	}
	for _, id := range []int{1, 3} {
		said := ask(id)
		if said.State != playableReady {
			t.Fatalf("%s: %+v", files[id-1].name, said)
		}
		probe, err := probePlayable(context.Background(), a.playablePath(int64(id)))
		if err != nil || !probe.fine() || probe.audio != "aac" || probe.duration < 1.5 {
			t.Errorf("copy of %s: %+v %v", files[id-1].name, probe, err)
		}
		if w := requestPurge(a, token, "GET", said.URL, ""); w.Code != 200 || w.Header().Get("Content-Type") != "video/mp4" || w.Body.Len() == 0 {
			t.Errorf("the copy: %d %v", w.Code, w.Header())
		}
	}
	guest, err := a.sessions.Create(context.Background(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/playable/1", "/api/playable/1/file", "/api/music?ids=1"} {
		if w := requestPurge(a, guest, "GET", path, ""); w.Code != 200 {
			t.Errorf("a guest at %s: %d", path, w.Code)
		}
	}
	if w := requestPurge(a, "wrong", "GET", "/api/playable/1/file", ""); w.Code != 401 {
		t.Errorf("without signing in: %d", w.Code)
	}
	if w := requestPurge(a, token, "GET", "/api/playable/99", ""); w.Code != 404 {
		t.Errorf("an unknown file: %d", w.Code)
	}

	// Little room: the copy not used for longest goes.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(a.playablePath(3), old, old); err != nil {
		t.Fatal(err)
	}
	a.trimPlayable(a.playablePath(1), 1)
	if regularFile(a.playablePath(3)) || !regularFile(a.playablePath(1)) {
		t.Error("the wrong copy was removed")
	}
	// The copy goes with its file.
	if n, err := a.deleteByWhere(httptest.NewRequest("POST", "/", nil), "id=1"); n != 1 || err != nil {
		t.Fatalf("delete: %d %v", n, err)
	}
	if regularFile(a.playablePath(1)) {
		t.Error("the copy of a deleted file stayed")
	}
	names, _ := os.ReadDir(a.playableDir())
	for _, n := range names {
		if strings.HasSuffix(n.Name(), ".tmp") {
			t.Errorf("%s was left behind", n.Name())
		}
	}
}

func TestPatiently(t *testing.T) {
	tries := 0
	if err := patiently(func() error {
		if tries++; tries < 3 {
			return os.ErrPermission
		}
		return nil
	}); err != nil || tries != 3 {
		t.Errorf("a file held for a moment: %v after %d tries", err, tries)
	}
	tries = 0
	if err := patiently(func() error { tries++; return os.ErrNotExist }); !errors.Is(err, os.ErrNotExist) || tries != 1 {
		t.Errorf("a file that is not there: %v after %d tries", err, tries)
	}
	if err := patiently(func() error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Errorf("a file held for good: %v", err)
	}
}

func TestPlayableQueue(t *testing.T) {
	var p playableCopies
	starts := 0
	start := func() { starts++ }
	if _, ahead := p.ask(1, true, start); ahead != 0 {
		t.Fatalf("%d before the first", ahead)
	}
	if id := p.next(); id != 1 {
		t.Fatalf("first: %d", id)
	}
	p.progress(1, 40)
	p.ask(2, true, start)
	if _, ahead := p.ask(3, true, start); ahead != 2 || starts != 1 {
		t.Fatalf("%d before the third, started %d times", ahead, starts)
	}
	if job, ahead := p.ask(1, true, start); job.percent != 40 || ahead != 0 {
		t.Fatalf("%+v %d", job, ahead)
	}
	// Nobody looks at the second any more.
	p.jobs[2].asked = time.Now().Add(-time.Minute)
	p.end(1, playableFailed)
	if id := p.next(); id != 3 {
		t.Fatalf("next: %d", id)
	}
	p.end(3, "")
	if p.next() != 0 || p.busy {
		t.Fatal("still busy")
	}
	if job, _ := p.ask(1, true, start); job.reason != playableFailed || starts != 1 {
		t.Fatalf("tried again at once: %+v", job)
	}
	p.jobs[1].ended = time.Now().Add(-time.Hour)
	if job, _ := p.ask(1, true, start); job.reason != "" || starts != 2 {
		t.Fatalf("not tried again: %+v", job)
	}
}

func TestPlayableQueueSignedInFirst(t *testing.T) {
	var p playableCopies
	start := func() {}
	p.ask(1, false, start)
	p.next()
	p.ask(2, false, start)
	p.ask(3, false, start)
	p.ask(4, true, start)
	p.ask(3, true, start)
	p.ask(2, false, start)
	if want := []int64{4, 3, 2}; !slices.Equal(p.waiting, want) {
		t.Fatalf("order %v, want %v", p.waiting, want)
	}
}
