package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
)

// speechFake is an engine: silence gives no text, sound gives what say
// returns.
type speechFake struct {
	mu    sync.Mutex
	calls int // with sound
	auth  string
	form  map[string]string
	say   func(call int, form map[string]string) (int, string)
	url   string
}

func newSpeechFake(t *testing.T, say func(int, map[string]string) (int, string)) *speechFake {
	t.Helper()
	f := &speechFake{say: say}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.ParseMultipartForm(64<<20) != nil {
			w.WriteHeader(404)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		wav, _ := io.ReadAll(file)
		if len(wav) < 44 || string(wav[:4]) != "RIFF" {
			w.WriteHeader(400)
			return
		}
		form := map[string]string{}
		for key, values := range r.MultipartForm.Value {
			form[key] = values[0]
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = r.Header.Get("Authorization")
		if strings.Trim(string(wav[44:]), "\x00") == "" {
			if form["response_format"] == "verbose_json" && form["model"] == "text-only" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"response_format 'verbose_json' is not compatible with model"}}`)
				return
			}
			fmt.Fprint(w, `{"text":"","segments":[]}`)
			return
		}
		f.calls++
		f.form = form
		status, body := f.say(f.calls, form)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

func (f *speechFake) heard() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func speechCall(t *testing.T, a *App, token, method, path, body string) (int, map[string]any) {
	t.Helper()
	code, raw := importReq(t, a, token, method, path, body)
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return code, out
}

func speechMedia(t *testing.T, a *App, message int, kind, name string, args ...string) int64 {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	rel := "Chat/" + kind + "/" + name
	path := filepath.Join(a.downloadsDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ffmpeg, append(append([]string{"-v", "error", "-y"}, args...), path)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	res, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_type,file_path,created_at) VALUES('-100','Chat',?,?,?,?,'2026-01-01 00:00:00')`, message, name, kind, rel)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func tone(seconds int) []string {
	return []string{"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=300:duration=%d", seconds), "-ar", "8000"}
}

func speechStatus(t *testing.T, a *App, token string, id int64) map[string]any {
	t.Helper()
	code, out := speechCall(t, a, token, "GET", fmt.Sprintf("/api/downloads/%d/transcript", id), "")
	if code != 200 {
		t.Fatalf("transcript = %d", code)
	}
	return out
}

func waitSpeech(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func connectSpeech(t *testing.T, a *App, token string, f *speechFake, model string) map[string]any {
	t.Helper()
	code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", fmt.Sprintf(`{"url":%q,"key":"secret-1","model":%q,"language":"th"}`, f.url, model))
	if code != 200 || out["connected"] != true || out["hasKey"] != true {
		t.Fatalf("connect = %d %v", code, out)
	}
	return out
}

func TestSpeechNewExistingAndSearch(t *testing.T) {
	a, token := archiveTestApp(t, true)
	fake := newSpeechFake(t, func(call int, form map[string]string) (int, string) {
		return 200, `{"text":"x","language":"thai","segments":[{"start":0,"end":1,"text":" hello there"},{"start":1.5,"end":2.5,"text":" ประชุมวันศุกร์ ตอนบ่าย"},
			{"start":2.5,"end":3,"text":"thanks for watching","no_speech_prob":0.9,"avg_logprob":-1.5}]}`
	})
	old := speechMedia(t, a, 1, "audio", "old.ogg", append(tone(4), "-c:a", "libopus", "-ar", "48000")...)
	mute := speechMedia(t, a, 2, "video", "mute.mp4", "-f", "lavfi", "-i", "color=size=64x64:duration=1", "-pix_fmt", "yuv420p")
	if code, _ := speechCall(t, a, token, "POST", "/api/speech/existing", `{"run":true}`); code != 409 {
		t.Fatalf("existing without an engine = %d", code)
	}
	view := connectSpeech(t, a, token, fake, "whisper")
	if view["timed"] != true || view["left"] != float64(2) || view["auto"] != false {
		t.Fatalf("view = %v", view)
	}
	if raw, _ := json.Marshal(view); strings.Contains(string(raw), "secret-1") {
		t.Fatal("the key is in the answer")
	}
	var stored string
	if err := a.db.Reader.QueryRow(`SELECT value FROM kv WHERE key=?`, speechKey).Scan(&stored); err != nil || strings.Contains(stored, "secret-1") {
		t.Fatalf("the key is stored in the clear: %v", err)
	}

	// New files only.
	if code, _ := speechCall(t, a, token, "PUT", "/api/speech", `{"auto":true}`); code != 200 {
		t.Fatal(code)
	}
	fresh := speechMedia(t, a, 3, "audio", "new.wav", tone(4)...)
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_id,sender_name,text,archived_at) VALUES('-100',3,1800000000,'7','Mai','ประชุมวันศุกร์ที่ออฟฟิศ',1),('-100',4,1800000000,'7','Mai','hello again',1)`); err != nil {
		t.Fatal(err)
	}
	a.speech.poke()
	waitSpeech(t, "the new file", func() bool { return speechStatus(t, a, token, fresh)["status"] == "done" })
	if fake.auth != "Bearer secret-1" || fake.form["language"] != "th" || fake.form["model"] != "whisper" {
		t.Fatalf("request = %q %v", fake.auth, fake.form)
	}
	got := speechStatus(t, a, token, fresh)
	segments := got["segments"].([]any)
	if len(segments) != 2 || segments[1].(map[string]any)["s"] != float64(1500) || segments[1].(map[string]any)["t"] != "ประชุมวันศุกร์ ตอนบ่าย" {
		t.Fatalf("segments = %v", segments)
	}
	if speechStatus(t, a, token, old)["status"] != "none" || fake.heard() != 1 {
		t.Fatal("an older file was sent without being asked for")
	}

	// Then the ones from before; a video without sound is simply done.
	if code, _ := speechCall(t, a, token, "POST", "/api/speech/existing", `{"run":true}`); code != 200 {
		t.Fatal(code)
	}
	waitSpeech(t, "the older files", func() bool {
		_, view := speechCall(t, a, token, "GET", "/api/speech", "")
		return view["existing"] == false && view["done"] == float64(3) && view["left"] == float64(0)
	})
	if speechStatus(t, a, token, mute)["status"] != "done" || fake.heard() != 2 {
		t.Fatalf("mute = %v, calls %d", speechStatus(t, a, token, mute), fake.heard())
	}

	// Written and spoken hits in one list, paged one by one.
	out := searchFor(t, a, token, url.Values{"q": {"ประชุมวันศุกร์"}})
	if len(out.Messages) != 3 || out.Total != 3 || out.Messages[0].Speech || !out.Messages[1].Speech || out.Messages[1].At != 1500 || out.Messages[1].FileID != fresh ||
		!out.Messages[1].Archive || out.Messages[2].FileID != old || out.Messages[2].Archive || out.Messages[2].Path != "Chat/audio/old.ogg" || !strings.HasPrefix(out.Messages[1].Snippet, "ประชุม") {
		t.Fatalf("search = %+v", out)
	}
	if n := len(searchFor(t, a, token, url.Values{"q": {`"there ประชุมวันศุกร์"`}}).Messages); n != 2 {
		t.Fatalf("a phrase over two segments = %d", n)
	}
	var walked []string
	for page, before := 0, ""; page < 10; page++ {
		params := url.Values{"q": {"hello"}, "limit": {"1"}}
		if before != "" {
			params.Set("before", before)
		}
		one := searchFor(t, a, token, params)
		for _, m := range one.Messages {
			walked = append(walked, fmt.Sprint(m.ID, m.Speech))
		}
		if before = one.Next; before == "" {
			break
		}
	}
	if strings.Join(walked, " ") != "4 false 3 true 1 true" {
		t.Fatalf("pages = %v", walked)
	}
	if n := len(searchFor(t, a, token, url.Values{"q": {"hello"}, "from": {"1790000000"}}).Messages); n != 2 {
		t.Fatalf("date filter = %d, want the message and the new file", n)
	}

	// Guests read a finished text and nothing else.
	guest, _ := a.sessions.Create(context.Background(), "guest")
	if out := speechStatus(t, a, guest, fresh); out["status"] != "done" || out["available"] != nil {
		t.Fatalf("guest = %v", out)
	}
	if code, _ := speechCall(t, a, guest, "GET", "/api/speech", ""); code != 403 {
		t.Fatalf("guest settings = %d", code)
	}

	// A deleted text stays away, and leaves the search.
	if code, out := speechCall(t, a, token, "DELETE", fmt.Sprintf("/api/downloads/%d/transcript", fresh), ""); code != 200 || out["status"] != "none" {
		t.Fatalf("delete = %d %v", code, out)
	}
	a.speech.poke()
	time.Sleep(100 * time.Millisecond)
	if speechStatus(t, a, token, fresh)["status"] != "none" || len(searchFor(t, a, token, url.Values{"q": {"ตอนบ่าย"}}).Messages) != 1 {
		t.Fatal("the deleted text came back")
	}
	if _, err := a.db.Writer.Exec(`DELETE FROM downloads WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	if out := searchFor(t, a, token, url.Values{"q": {"ตอนบ่าย"}}); len(out.Messages) != 0 || out.Total != 0 {
		t.Fatalf("text of a deleted file = %+v", out)
	}
}

func TestSpeechTextOnlyModelAndLongFiles(t *testing.T) {
	a, token := archiveTestApp(t, true)
	fake := newSpeechFake(t, func(call int, form map[string]string) (int, string) {
		if form["response_format"] != "json" {
			return 400, `{"error":"no"}`
		}
		return 200, fmt.Sprintf(`{"text":"part %d"}`, call)
	})
	if view := connectSpeech(t, a, token, fake, "text-only"); view["timed"] != false {
		t.Fatalf("view = %v", view)
	}
	speechCall(t, a, token, "PUT", "/api/speech", `{"auto":true,"maxMinutes":1}`)
	long := speechMedia(t, a, 1, "audio", "long.wav", tone(100)...)
	a.speech.poke()
	waitSpeech(t, "the limit", func() bool {
		_, view := speechCall(t, a, token, "GET", "/api/speech", "")
		return view["tooLong"] == float64(1)
	})
	if fake.heard() != 0 || speechStatus(t, a, token, long)["status"] != "none" {
		t.Fatal("a file over the limit was sent")
	}
	// Asked for by hand the limit does not count.
	if code, _ := speechCall(t, a, token, "POST", fmt.Sprintf("/api/downloads/%d/transcript", long), ""); code != 200 {
		t.Fatal(code)
	}
	waitSpeech(t, "the long file", func() bool { return speechStatus(t, a, token, long)["status"] == "done" })
	segments := speechStatus(t, a, token, long)["segments"].([]any)
	if len(segments) < 5 {
		t.Fatalf("segments = %v", segments)
	}
	last := int64(0)
	for i, raw := range segments {
		s := raw.(map[string]any)
		start, end := int64(s["s"].(float64)), int64(s["e"].(float64))
		if start != last || end <= start || end-start > 20000 || s["t"] != fmt.Sprintf("part %d", i+1) {
			t.Fatalf("segments = %v", segments)
		}
		last = end
	}
	if last < 99900 || last > 100100 {
		t.Fatalf("ends at %d", last)
	}
}

func TestSpeechProblems(t *testing.T) {
	a, token := archiveTestApp(t, true)
	answer := func(int, map[string]string) (int, string) {
		return 200, `{"text":"good","segments":[{"start":0,"end":1,"text":"good"}]}`
	}
	var mu sync.Mutex
	fake := newSpeechFake(t, func(call int, form map[string]string) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		return answer(call, form)
	})
	set := func(next func(int, map[string]string) (int, string)) { mu.Lock(); answer = next; mu.Unlock() }
	code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", `{"url":"http://127.0.0.1:1","model":"m"}`)
	if code != 422 || out["code"] != "ENGINE_UNREACHABLE" {
		t.Fatalf("nobody there = %d %v", code, out)
	}
	code, out = speechCall(t, a, token, "PUT", "/api/speech/engine", fmt.Sprintf(`{"url":%q,"model":"m"}`, fake.url+"/wrong"))
	if code != 422 || out["code"] != "ENGINE_REFUSED" {
		t.Fatalf("wrong path = %d %v", code, out)
	}
	connectSpeech(t, a, token, fake, "whisper")
	// Another server never gets the stored key.
	other := newSpeechFake(t, answer)
	if code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", fmt.Sprintf(`{"url":%q,"model":"m"}`, other.url)); code != 200 || out["hasKey"] != false || other.auth != "" {
		t.Fatalf("key moved along: %d %v %q", code, out, other.auth)
	}
	connectSpeech(t, a, token, fake, "whisper")

	id := speechMedia(t, a, 1, "audio", "a.wav", tone(2)...)
	ask := func() {
		t.Helper()
		if code, _ := speechCall(t, a, token, "POST", fmt.Sprintf("/api/downloads/%d/transcript", id), ""); code != 200 {
			t.Fatal(code)
		}
	}
	// Too many requests: the file waits, nothing is marked.
	set(func(int, map[string]string) (int, string) { return 429, `{"error":{"message":"slow down"}}` })
	ask()
	waitSpeech(t, "the pause", func() bool {
		_, view := speechCall(t, a, token, "GET", "/api/speech", "")
		return view["retryAt"].(float64) > 0 && strings.Contains(view["lastError"].(string), "slow down")
	})
	if got := speechStatus(t, a, token, id); got["status"] != "queued" || !strings.Contains(got["error"].(string), "slow down") {
		t.Fatalf("waiting = %v", got)
	}
	// This one file is refused.
	set(func(int, map[string]string) (int, string) { return 400, `{"error":{"message":"bad sound"}}` })
	ask()
	waitSpeech(t, "the refusal", func() bool { return speechStatus(t, a, token, id)["status"] == "failed" })
	if got := speechStatus(t, a, token, id); !strings.Contains(got["error"].(string), "bad sound") {
		t.Fatalf("failed = %v", got)
	}
	// It works again; a later failure leaves that text.
	set(func(int, map[string]string) (int, string) {
		return 200, `{"text":"good","segments":[{"start":0,"end":1,"text":"good"}]}`
	})
	ask()
	waitSpeech(t, "the text", func() bool { return speechStatus(t, a, token, id)["status"] == "done" })
	set(func(int, map[string]string) (int, string) { return 400, `{"error":{"message":"bad sound"}}` })
	ask()
	waitSpeech(t, "the second refusal", func() bool {
		got := speechStatus(t, a, token, id)
		return got["status"] == "done" && got["error"] != "" && len(got["segments"].([]any)) == 1
	})

	// Not a sound file at all.
	broken := speechMedia(t, a, 2, "audio", "b.wav", tone(1)...)
	if err := os.WriteFile(filepath.Join(a.downloadsDir, "Chat", "audio", "b.wav"), []byte("nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := speechCall(t, a, token, "POST", fmt.Sprintf("/api/downloads/%d/transcript", broken), ""); code != 200 {
		t.Fatal(code)
	}
	waitSpeech(t, "the broken file", func() bool { return speechStatus(t, a, token, broken)["status"] == "failed" })

	// Disconnecting keeps the texts.
	if code, out := speechCall(t, a, token, "DELETE", "/api/speech", ""); code != 200 || out["connected"] != false || out["hasKey"] != false || out["done"] != float64(1) {
		t.Fatalf("disconnect = %d %v", code, out)
	}
}

func TestSpeechStopsAndRestarts(t *testing.T) {
	a, token := archiveTestApp(t, true)
	release := make(chan struct{})
	started := make(chan struct{}, 10)
	fake := newSpeechFake(t, func(int, map[string]string) (int, string) {
		started <- struct{}{}
		<-release
		return 200, `{"text":"late","segments":[{"start":0,"end":1,"text":"late"}]}`
	})
	id := speechMedia(t, a, 1, "audio", "a.wav", tone(2)...)
	connectSpeech(t, a, token, fake, "whisper")
	speechCall(t, a, token, "POST", "/api/speech/existing", `{"run":true}`)
	<-started
	if got := speechStatus(t, a, token, id); got["status"] != "running" {
		t.Fatalf("running = %v", got)
	}
	speechCall(t, a, token, "POST", "/api/speech/existing", `{"run":false}`)
	waitSpeech(t, "the stop", func() bool { return speechStatus(t, a, token, id)["status"] == "none" })
	close(release)
	_, view := speechCall(t, a, token, "GET", "/api/speech", "")
	if view["existing"] != false || view["done"] != float64(0) || view["left"] != float64(1) || view["lastError"] != "" {
		t.Fatalf("after stop = %v", view)
	}
	// What the settings say survives a restart.
	fresh := newSpeechService(a)
	if err := fresh.load(context.Background()); err != nil || fresh.state != a.speech.state || !fresh.state.connected() {
		t.Fatalf("loaded %+v (%v)", fresh.state, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSpeechBuiltIn(t *testing.T) {
	a, token := archiveTestApp(t, true)
	// Nothing is played here, so it also runs where ffmpeg is not installed.
	a.speech.ffmpeg = func() string { return "ffmpeg" }
	var asked atomic.Int64
	hang := make(chan struct{})
	a.speech.downloads = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if asked.Add(1) == 1 {
			return &http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway", Body: http.NoBody}, nil
		}
		select {
		case <-hang:
		case <-r.Context().Done():
		}
		return nil, errors.New("gone")
	})}
	for body, want := range map[string]string{`{"pack":"some"}`: "BAD_PACK", `{"pack":"th-en","language":"ja"}`: "BAD_LANGUAGE"} {
		if code, out := speechCall(t, a, token, "PUT", "/api/speech/local", body); code != 400 || out["code"] != want {
			t.Errorf("%s = %d %v", body, code, out)
		}
	}
	code, out := speechCall(t, a, token, "PUT", "/api/speech/local", `{"pack":"all","auto":true}`)
	if code != 200 || out["connected"] != true || out["local"] != "all" || out["auto"] != true || out["url"] != "" {
		t.Fatalf("turn on = %d %v", code, out)
	}
	view := func() map[string]any {
		_, out := speechCall(t, a, token, "GET", "/api/speech", "")
		return out
	}
	// A download that fails says so and waits; asking again starts it at once.
	waitSpeech(t, "the failed download shows", func() bool {
		return strings.Contains(fmt.Sprint(view()["lastError"]), "502") && view()["download"] == nil
	})
	if code, out := speechCall(t, a, token, "PUT", "/api/speech/local", `{"pack":"th-en","language":"th"}`); code != 200 || out["lastError"] != "" || out["auto"] != true {
		t.Fatalf("change = %d %v", code, out)
	}
	waitSpeech(t, "the download runs", func() bool { return view()["download"] != nil })
	// Another engine ends the download.
	fake := newSpeechFake(t, func(int, map[string]string) (int, string) { return 200, `{"text":"x"}` })
	if out := connectSpeech(t, a, token, fake, "m"); out["local"] != "" || out["model"] != "m" {
		t.Fatalf("connect = %v", out)
	}
	waitSpeech(t, "the download ends", func() bool { return view()["download"] == nil })
	speechCall(t, a, token, "PUT", "/api/speech/local", `{"pack":"all"}`)
	if code, out := speechCall(t, a, token, "DELETE", "/api/speech", ""); code != 200 || out["connected"] != false || out["local"] != "" {
		t.Fatalf("turn off = %d %v", code, out)
	}
	waitSpeech(t, "the files are gone", func() bool {
		_, err := os.Stat(filepath.Join(a.dataDir, "speech"))
		return view()["download"] == nil && os.IsNotExist(err)
	})
	close(hang)
}

// This program on another computer: no model name is needed, and while it is
// getting ready no file is given up.
func TestSpeechOnAnotherComputer(t *testing.T) {
	a, token := archiveTestApp(t, true)
	var busy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if busy.Load() {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"message":"still being downloaded"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":"","segments":[],"tgdl":{"model":"built-in/all"}}`))
	}))
	defer server.Close()
	connect := fmt.Sprintf(`{"url":%q,"key":"k","model":""}`, server.URL)
	code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", connect)
	if code != 200 || out["model"] != "built-in/all" || out["local"] != "" || out["timed"] != true {
		t.Fatalf("connect = %d %v", code, out)
	}
	busy.Store(true)
	if code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", connect); code != 422 || !strings.Contains(fmt.Sprint(out["error"]), "still being downloaded") {
		t.Errorf("not ready = %d %v", code, out)
	}
	a.speech.mu.Lock()
	state := a.speech.state
	a.speech.mu.Unlock()
	file := &speechFile{id: speechMedia(t, a, 1, "audio", "a.wav", tone(1)...), name: "a.wav"}
	for range speechTries + 1 {
		a.speech.problem(t.Context(), state, file, &asr.Error{Status: 503, Message: "still being downloaded", RetryAfter: 30 * time.Second})
	}
	if got := speechStatus(t, a, token, file.id); got["status"] == "failed" {
		t.Errorf("the file was given up: %v", got)
	}
	other := newSpeechFake(t, func(int, map[string]string) (int, string) { return 200, `{"text":"x"}` })
	if code, out := speechCall(t, a, token, "PUT", "/api/speech/engine", fmt.Sprintf(`{"url":%q,"model":""}`, other.url)); code != 400 || out["code"] != "NO_MODEL" {
		t.Errorf("another engine without a model = %d %v", code, out)
	}
}
