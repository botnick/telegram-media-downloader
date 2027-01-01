package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Two chats, "Mine" (-1) and "Hidden" (-2), whose names, files and texts all
// carry a word, so that an answer that tells about the other chat is found.
func peopleFixture(t *testing.T) (a *App, admin string) {
	t.Helper()
	a, admin = archiveTestApp(t, false)
	ctx := context.Background()
	cfg, _ := a.config.Load(ctx)
	cfg["groups"] = []any{
		map[string]any{"id": "-1", "name": "Mine", "enabled": true, "autoForward": map[string]any{"destination": "secretplace"}},
		map[string]any{"id": "-2", "name": "Hidden", "enabled": true},
	}
	if err := a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	photos := filepath.Join(a.dataDir, "photos")
	if err := os.MkdirAll(photos, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, chat := range []string{"Mine", "Hidden", "Mine", "Hidden"} {
		id := i + 1
		kind, ext := "photo", "jpg"
		if id > 2 {
			kind, ext = "audio", "mp3"
		}
		writeDownload(t, a, id, fmt.Sprintf("%s/images/%s%d.%s", chat, chat, id, ext), chat+" bytes")
		group := -1 - i%2
		if _, err := a.db.Writer.Exec(`UPDATE downloads SET group_id=?,group_name=?,caption=?,file_type=?,posted_at=? WHERE id=?`,
			fmt.Sprint(group), chat, "holiday #trip "+chat, kind, time.Now().AddDate(-1, 0, 0).Unix(), id); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(photos, fmt.Sprintf("%d.jpg", group)), []byte(chat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return a, admin
}

func personCookie(t *testing.T, a *App, code string, want int) string {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, code)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		return c.Value
	}
	return ""
}

func TestPersonSeesTheirChatsOnly(t *testing.T) {
	a, admin := peopleFixture(t)
	made := watchCall(t, a, admin, "POST", "/api/people", `{"name":" Mum ","chats":["-1"],"download":false}`, 200)
	code := made["code"].(string)
	one := fmt.Sprint("/api/people/", made["id"])
	if !regexp.MustCompile(`^[a-z0-9]{4}(-[a-z0-9]{4}){3}$`).MatchString(code) {
		t.Fatal(code)
	}
	token := personCookie(t, a, " "+strings.ToUpper(strings.ReplaceAll(code, "-", " ")), 200)
	get := func(path string) (int, string) { t.Helper(); return archiveGet(t, a, token, path) }

	// What they may ask for works and is about their chat.
	for path, want := range map[string]string{
		"/api/auth_check":                                      `"name":"Mum"`,
		"/api/downloads":                                       "Mine",
		"/api/downloads/all":                                   "Mine3.mp3",
		"/api/downloads/-1":                                    "Mine1.jpg",
		"/api/downloads/search?q=holiday":                      "Mine1.jpg",
		"/api/downloads/search?q=Mine":                         "Mine1.jpg",
		"/api/groups":                                          `"name":"Mine"`,
		"/api/groups/-1/stats":                                 `"totalFiles":2`,
		"/api/groups/-1/files":                                 "Mine1.jpg",
		"/api/groups/-1/photo":                                 "Mine",
		"/photos/-1.jpg":                                       "Mine",
		"/api/stats":                                           `"totalFiles":2`,
		"/api/timeline":                                        `"count":2`,
		"/api/year?zone=UTC":                                   `"files":2,"from"`,
		"/api/on-this-day?zone=UTC":                            "Mine1.jpg",
		"/api/music?ids=3,4":                                   `"3"`,
		"/api/downloads/1/transcript":                          `"status":"none"`,
		"/files/Mine/images/Mine1.jpg?inline=1":                "Mine bytes",
		"/files/Mine%2Fimages%2FMine1.jpg?inline=1":            "Mine bytes",
		"/files/data/downloads/Mine/images/Mine1.jpg?inline=1": "Mine bytes",
	} {
		status, body := get(path)
		if status != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s", path, status, body)
		}
		if strings.Contains(body, "Hidden") || strings.Contains(body, "secretplace") || strings.Contains(body, `"4"`) {
			t.Errorf("%s tells about the other chat: %s", path, body)
		}
	}
	// Asking for the other chat in every way there is.
	for _, path := range []string{
		"/api/downloads/-2", "/api/downloads/search?q=Hidden", "/api/downloads/search?q=holiday&groupId=-2", "/api/downloads/all?file=2", "/api/downloads/all?tag=trip&type=audio",
		"/api/downloads/all?like=2", "/api/downloads/undated", "/api/timeline?groupId=-2", "/api/groups/-2/stats", "/api/groups/-2/files", "/api/groups/-2/photo", "/photos/-2.jpg", "/photos/-2",
		"/api/thumbs/2", "/api/seekbar/meta/2", "/api/seekbar/sprite/2", "/api/playable/4", "/api/playable/4/file", "/api/music/4/lyrics", "/api/music?ids=4",
		"/api/downloads/2/transcript", "/api/downloads/2/picture-text", "/files/Hidden/images/Hidden2.jpg?inline=1", "/files/Mine/../Hidden/images/Hidden2.jpg?inline=1",
		"/files/Mine%2F..%2FHidden%2Fimages%2FHidden2.jpg?inline=1", "/files/Hidden%5Cimages%5CHidden2.jpg?inline=1", "/files/Hidden2.jpg?inline=1",
		"/files/Mine/images/Mine1.jpg?inline=1&peer=x", "/files/_clusterref/x/1?inline=1", "/api/albums", "/api/albums/hashtags", "/api/files/token", "/api/monitor/status",
	} {
		status, body := get(path)
		body = strings.Replace(body, `"q":"Hidden"`, "", 1)
		if status != 307 && strings.Contains(body, "Hidden") || strings.Contains(body, `"count":`) || status == 200 && strings.Contains(path, "/files/") {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	if status, _ := get("/files/Mine/images/Mine1.jpg"); status != 403 {
		t.Error("downloaded without being allowed to:", status)
	}

	// Whatever else the server answers to is closed, also what comes later.
	listed := map[string]bool{}
	for _, name := range []string{"downloads", "downloads/all", "downloads/search", "timeline", "year", "on-this-day", "music", "groups", "stats", "auth_check", "version", "version/check", "login", "logout"} {
		listed["/api/"+name] = true
	}
	sources, _ := filepath.Glob("*.go")
	routes := 0
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") || name == "people_routes.go" {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`"(GET|POST|PUT|PATCH|DELETE) (/(?:api|v1)/[^" ]*)"`).FindAllStringSubmatch(string(raw), -1) {
			path := regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(m[2], "2")
			if listed[path] && (m[1] == "GET" || path == "/api/login" || path == "/api/logout") || strings.HasPrefix(path, "/api/cluster/") {
				continue
			}
			routes++
			r := httptest.NewRequest(m[1], path, strings.NewReader("{}"))
			r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
			w := httptest.NewRecorder()
			a.Handler().ServeHTTP(w, r)
			if w.Code < 400 {
				t.Errorf("%s %s is open: %d %s", m[1], path, w.Code, w.Body)
			}
		}
	}
	if routes < 250 {
		t.Error("looked at only", routes, "routes")
	}

	// A change applies where they are signed in already.
	watchCall(t, a, admin, "PUT", one, `{"name":"Mum","chats":["-2"],"download":true}`, 200)
	if status, body := get("/files/Hidden/images/Hidden2.jpg"); status != 200 || body != "Hidden bytes" {
		t.Error(status, body)
	}
	if status, _ := get("/api/downloads/-1"); status != 404 {
		t.Error("still sees the chat that was taken away:", status)
	}
	past := time.Now().Add(-time.Minute).UnixMilli()
	watchCall(t, a, admin, "PUT", one, fmt.Sprintf(`{"name":"Mum","chats":["-1"],"until":%d}`, past), 200)
	if status, _ := get("/api/downloads"); status != 401 {
		t.Error("access has ended:", status)
	}
	personCookie(t, a, code, 401)
	watchCall(t, a, admin, "PUT", one, `{"name":"Mum","chats":["-1"],"until":0}`, 200)
	if status, _ := get("/api/downloads"); status != 200 {
		t.Error("access is back:", status)
	}
	renewed := watchCall(t, a, admin, "POST", one+"/code", `{}`, 200)["code"].(string)
	if status, _ := get("/api/downloads"); status != 401 {
		t.Error("a new code signs out:", status)
	}
	personCookie(t, a, code, 401)
	token = personCookie(t, a, renewed, 200)
	if seen := watchCall(t, a, admin, "GET", "/api/people", "", 200)["people"].([]any)[0].(map[string]any); seen["lastSeen"] == 0.0 || seen["code"] != nil {
		t.Error(seen)
	}
	watchCall(t, a, admin, "DELETE", one, "", 200)
	if status, _ := get("/api/downloads"); status != 401 {
		t.Error("removed:", status)
	}
	watchCall(t, a, admin, "DELETE", one, "", 404)
	watchCall(t, a, admin, "POST", "/api/people", `{"name":"Mum","chats":[]}`, 400)
	watchCall(t, a, admin, "POST", "/api/people", `{"name":" ","chats":["-1"]}`, 400)
}

// Where a path alone does not say whose file it is.
func TestPersonFilePaths(t *testing.T) {
	a, admin := peopleFixture(t)
	code := watchCall(t, a, admin, "POST", "/api/people", `{"name":"P","chats":["-1"]}`, 200)["code"].(string)
	token := personCookie(t, a, code, 200)
	status := func(path string) int {
		t.Helper()
		got, _ := archiveGet(t, a, token, "/files/"+url.PathEscape(path))
		return got
	}
	set := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Writer.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// A file two chats share is theirs too.
	set(`UPDATE downloads SET file_path='Hidden/images/Hidden2.jpg' WHERE id=1`)
	if got := status("Hidden/images/Hidden2.jpg"); got != 200 {
		t.Error("shared file:", got)
	}
	// Entries of old versions have the bare name, or the slashes of Windows.
	set(`UPDATE downloads SET file_path='Mine1.jpg' WHERE id=1`)
	if got := status("Mine/images/Mine1.jpg"); got != 200 {
		t.Error("bare name:", got)
	}
	set(`UPDATE downloads SET file_path='Mine\images\Mine1.jpg' WHERE id=1`)
	if got := status("Mine/images/Mine1.jpg"); got != 200 {
		t.Error("backslashes:", got)
	}
	set(`UPDATE downloads SET file_path='Hidden2.jpg' WHERE id=2`)
	if got := status("Hidden/images/Hidden2.jpg"); got != 404 {
		t.Error("bare name of the other chat:", got)
	}
	// An archived entry of theirs does not open a file of the other chat that
	// has taken its place.
	set(`UPDATE downloads SET file_path=NULL,archive_location='x',archive_path='Hidden/images/Hidden4.mp3' WHERE id=1`)
	if got := status("Hidden/images/Hidden4.mp3"); got != 404 {
		t.Error("place taken:", got)
	}
}

func TestPersonHearsNoEvents(t *testing.T) {
	hub := ws.NewHub(4)
	person, guest := hub.Add("person"), hub.Add("guest")
	hub.Broadcast(ws.Event{Type: "download_complete"})
	hub.BroadcastBatch([]ws.Event{{Type: "file_deleted"}})
	if len(person.Events()) != 0 || len(guest.Events()) != 2 {
		t.Fatal(len(person.Events()), len(guest.Events()))
	}
}
