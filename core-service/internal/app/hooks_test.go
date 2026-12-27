package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type hookSeen struct {
	method, path, auth, signature, event, kind string
	raw                                        []byte
	body                                       map[string]any
}

// hookServer keeps what it is sent; answer may refuse.
func hookServer(t *testing.T, answer func(w http.ResponseWriter, n int) bool) (*httptest.Server, func() []hookSeen) {
	t.Helper()
	var mu sync.Mutex
	var seen []hookSeen
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s := hookSeen{method: r.Method, path: r.URL.RequestURI(), auth: r.Header.Get("Authorization"), signature: r.Header.Get("X-Tgdl-Signature"), event: r.Header.Get("X-Tgdl-Event"), kind: r.Header.Get("Content-Type"), raw: raw}
		_ = json.Unmarshal(raw, &s.body)
		mu.Lock()
		seen = append(seen, s)
		n := len(seen)
		mu.Unlock()
		if answer == nil || !answer(w, n) {
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(server.Close)
	return server, func() []hookSeen { mu.Lock(); defer mu.Unlock(); return append([]hookSeen{}, seen...) }
}

func TestWebhooks(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	clock := time.Now()
	a.hooks.now = func() time.Time { return clock }
	add := func(from, to int) {
		t.Helper()
		for id := from; id <= to; id++ {
			writeDownload(t, a, id, fmt.Sprintf("Chat/images/f%d.jpg", id), "0123")
		}
	}
	settle := func(id string) {
		a.hooks.deliver(ctx, id)
		clock = clock.Add(2 * time.Minute)
		a.hooks.deliver(ctx, id)
	}
	add(1, 3)
	server, seen := hookServer(t, func(w http.ResponseWriter, n int) bool {
		if n == 3 {
			w.Header().Set("Retry-After", "120")
			http.Error(w, `{"message":"slow down"}`, 429)
			return true
		}
		return false
	})
	made := call("POST", "/api/webhooks", `{"kind":"json","name":" My  script ","url":"`+server.URL+`/in?key=s3cret","token":"sign","events":{"daily":true}}`, 200)
	id := made["id"].(string)
	if made["name"] != "My script" || strings.Contains(fmt.Sprint(made), "s3cret") || strings.Contains(fmt.Sprint(call("GET", "/api/webhooks", "", 200)), "s3cret") {
		t.Fatal(made)
	}
	if stored := trashText(t, a, `SELECT value FROM kv WHERE key='webhooks'`); strings.Contains(stored, "s3cret") {
		t.Fatal("the address is stored readable")
	}
	settle(id)
	if len(seen()) != 0 {
		t.Fatal("told about files from before", seen())
	}

	add(4, 5)
	trashExec(t, a, `UPDATE downloads SET caption='Fuji "ภูเขา"',posted_at=1767225600,group_name='Nature' WHERE id=4`)
	trashExec(t, a, `INSERT INTO downloads(id,group_id,message_id,file_name) VALUES(6,'-100',-77,'found by a scan.jpg')`)
	a.hooks.deliver(ctx, id)
	if len(seen()) != 0 {
		t.Fatal("did not wait for the rest of the burst")
	}
	settle(id)
	got := seen()
	if len(got) != 1 || got[0].path != "/in?key=s3cret" || got[0].event != "files" || got[0].body["count"] != 2.0 {
		t.Fatal(got)
	}
	mac := hmac.New(sha256.New, []byte("sign"))
	mac.Write(got[0].raw)
	if got[0].signature != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature")
	}
	file := got[0].body["files"].([]any)[0].(map[string]any)
	if file["caption"] != `Fuji "ภูเขา"` || file["path"] != "Chat/images/f4.jpg" || file["postedAt"] != "2026-01-01T00:00:00Z" || file["chat"].(map[string]any)["name"] != "Nature" {
		t.Fatal(file)
	}

	// A long list goes out in pages; a refusal waits and nothing is lost.
	add(10, 259)
	settle(id) // page 1, then page 2 is refused
	if got = seen(); len(got) != 3 || len(got[1].body["files"].([]any)) != 100 {
		t.Fatal(len(got))
	}
	view := call("GET", "/api/webhooks", "", 200)["webhooks"].([]any)[0].(map[string]any)
	if view["lastError"] != "answered 429: slow down" {
		t.Fatal(view)
	}
	clock = clock.Add(time.Minute)
	a.hooks.deliver(ctx, id)
	if len(seen()) != 3 {
		t.Fatal("did not wait as long as it was asked to")
	}
	clock = clock.Add(2 * time.Minute)
	restarted := newHookService(a)
	if err := restarted.load(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.now = a.hooks.now
	restarted.deliver(ctx, id)
	clock = clock.Add(2 * time.Minute)
	restarted.deliver(ctx, id)
	told := map[float64]int{}
	for i, m := range seen() {
		if i == 2 {
			continue // refused
		}
		for _, f := range m.body["files"].([]any) {
			told[f.(map[string]any)["id"].(float64)]++
		}
	}
	if len(told) != 252 {
		t.Fatal("told about", len(told))
	}
	for id, n := range told {
		if n != 1 {
			t.Fatal("told twice about", id)
		}
	}
	if err := a.hooks.load(ctx); err != nil {
		t.Fatal(err)
	}

	// Alerts reach webhooks without a bot, once, in order and in their language.
	if !a.hooks.wants("disk") || !a.alerts.wantsLocked("daily") {
		t.Fatal("wants")
	}
	if err := a.alerts.raise(ctx, "disk", "disk_low", "disk_low", "free", "1 GB", "limit", "5 GB"); err != nil {
		t.Fatal(err)
	}
	_ = a.alerts.raise(ctx, "disk", "disk_low", "disk_low", "free", "1 GB", "limit", "5 GB")
	_ = a.alerts.clear(ctx, "disk", "disk_low", "disk_ok", "free", "9 GB")
	before := len(seen())
	a.hooks.deliver(ctx, id)
	got = seen()[before:]
	if len(got) != 2 || got[0].event != "disk_low" || got[0].body["over"] != false || got[1].body["over"] != true || !strings.Contains(got[0].body["text"].(string), "1 GB") {
		t.Fatal(got)
	}

	// Chosen chats only.
	call("PUT", "/api/webhooks/"+id, `{"chats":["-7"]}`, 200)
	add(300, 301)
	trashExec(t, a, `UPDATE downloads SET group_id='-7' WHERE id=301`)
	before = len(seen())
	settle(id)
	if got = seen()[before:]; len(got) != 1 || got[0].body["count"] != 1.0 {
		t.Fatal(got)
	}
	// What came while it was off is not told later.
	call("PUT", "/api/webhooks/"+id, `{"enabled":false,"chats":[]}`, 200)
	add(310, 311)
	call("PUT", "/api/webhooks/"+id, `{"enabled":true}`, 200)
	before = len(seen())
	settle(id)
	if len(seen()) != before {
		t.Fatal("old news")
	}
	call("DELETE", "/api/webhooks/"+id, "", 200)
	if a.hooks.wants("disk") {
		t.Fatal("removed")
	}
}

func TestWebhookKinds(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	call := func(path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, "POST", path, body, want)
	}
	for body, code := range map[string]string{
		`{"kind":"discord","url":"https://evil.example/api/webhooks/1/x"}`: "NOT_DISCORD",
		`{"kind":"discord","url":"http://discord.com/api/webhooks/1/x"}`:   "NOT_DISCORD",
		`{"kind":"ntfy","url":"https://ntfy.sh/"}`:                         "NO_TOPIC",
		`{"kind":"json","url":"file:///etc/passwd"}`:                       "BAD_URL",
		`{"kind":"json","url":""}`:                                         "BAD_URL",
		`{"kind":"jellyfin","url":"http://nas:8096"}`:                      "NO_TOKEN",
		`{"kind":"mail","url":"http://nas"}`:                               "BAD_KIND",
	} {
		if got := call("/api/webhooks", body, 400); got["code"] != code {
			t.Fatal(body, got)
		}
	}
	server, seen := hookServer(t, nil)
	call("/api/webhooks/test", `{"kind":"ntfy","url":"`+server.URL+`/push/my-topic","token":"tk_1"}`, 200)
	got := seen()[0]
	if got.path != "/push/" || got.auth != "Bearer tk_1" || got.body["topic"] != "my-topic" {
		t.Fatal(got)
	}
	call("/api/webhooks/test", `{"kind":"jellyfin","url":"`+server.URL+`/jf/","token":"key"}`, 200)
	if got = seen()[1]; got.method != "GET" || got.path != "/jf/System/Info" || got.auth != `MediaBrowser Token="key"` {
		t.Fatal(got)
	}
	// Failures say why without repeating the secret address.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if out := call("/api/webhooks/test", `{"kind":"json","url":"`+closed.URL+`/s3cret"}`, 422); strings.Contains(out["error"].(string), "s3cret") || out["error"] == "" {
		t.Fatal(out)
	}
	moved := httptest.NewServer(http.RedirectHandler(server.URL, 302))
	defer moved.Close()
	before := len(seen())
	if out := call("/api/webhooks/test", `{"kind":"json","url":"`+moved.URL+`"}`, 422); !strings.Contains(out["error"].(string), "redirected") || len(seen()) != before {
		t.Fatal(out)
	}

	// Discord: one message with small pictures, and names stay plain text.
	writeDownload(t, a, 1, "Chat/images/a_b.jpg", "x")
	trashExec(t, a, `UPDATE downloads SET group_name='*Star* @everyone',file_type='photo' WHERE id=1`)
	thumb := thumbCachePath(a.dataDir+"/thumbs", 1)
	writeTestFile(t, thumb, "RIFF\x20\x00\x00\x00WEBPVP8 "+strings.Repeat("x", 40))
	target := hookTarget{Kind: "discord", Lang: "en", Pictures: true, Chats: []string{}, Events: map[string]bool{"files": true}}
	news, err := a.hooks.news(ctx, target)
	if err != nil || news.count != 1 {
		t.Fatal(news, err)
	}
	if err := a.hooks.send(ctx, target, hookAddress{URL: server.URL + "/api/webhooks/1/x?thread_id=5"}, "files", filesText("en", news, "discord"), false, &news); err != nil {
		t.Fatal(err)
	}
	got = seen()[len(seen())-1]
	_, params, _ := mime.ParseMediaType(got.kind)
	form, err := multipart.NewReader(strings.NewReader(string(got.raw)), params["boundary"]).ReadForm(1 << 20)
	if err != nil || len(form.File["files[0]"]) != 1 || got.path != "/api/webhooks/1/x?thread_id=5&wait=true" {
		t.Fatal(got.path, err)
	}
	if payload := form.Value["payload_json"][0]; !strings.Contains(payload, `\\*Star\\* @everyone: a\\_b.jpg`) || !strings.Contains(payload, `"parse":[]`) {
		t.Fatal(payload)
	}
	target.Kind = "jellyfin"
	if err := a.hooks.send(ctx, target, hookAddress{URL: server.URL, Token: "k"}, "files", "", false, &news); err != nil {
		t.Fatal(err)
	}
	if got = seen()[len(seen())-1]; got.method != "POST" || got.path != "/Library/Refresh" {
		t.Fatal(got)
	}
}

func writeTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// hookTestApp sends only when the test says so.
func hookTestApp(t *testing.T) (*App, string) {
	t.Helper()
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), manualForwards: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, token
}
