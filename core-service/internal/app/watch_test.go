package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func watchCall(t *testing.T, a *App, token, method, path, body string, want int) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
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

func watchIDs(out map[string]any) string {
	ids := []any{}
	for _, f := range out["files"].([]any) {
		ids = append(ids, f.(map[string]any)["id"])
	}
	return fmt.Sprint(ids)
}

func TestContinueWatching(t *testing.T) {
	a, token := archiveTestApp(t, false)
	for id := 1; id <= 5; id++ {
		writeDownload(t, a, id, fmt.Sprintf("x/v%d.mp4", id), "x")
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type='video'`); err != nil {
		t.Fatal(err)
	}
	put := func(id int, position, duration float64) bool {
		t.Helper()
		return watchCall(t, a, token, "PUT", fmt.Sprintf("/api/watch/%d", id), fmt.Sprintf(`{"position":%v,"duration":%v}`, position, duration), 200)["done"].(bool)
	}
	list := func() string { t.Helper(); return watchIDs(watchCall(t, a, token, "GET", "/api/watch", "", 200)) }
	put(1, 600, 3600)
	if _, err := a.db.Writer.Exec(`UPDATE tgdl_watch SET updated_at=1`); err != nil {
		t.Fatal(err)
	}
	put(2, 31, 300)
	put(3, 50, 200)  // too short to list
	put(4, 12, 3600) // barely started
	if got := list(); got != "[2 1]" {
		t.Fatal("listed", got)
	}
	// Every device gets the same place, also for what is not listed.
	if got := watchCall(t, a, token, "GET", "/api/watch/3", "", 200); got["position"] != 50.0 || got["known"] != true {
		t.Fatal(got)
	}
	if got := watchCall(t, a, token, "GET", "/api/watch/5", "", 200); got["known"] != false {
		t.Fatal(got)
	}
	// Taken off the list it keeps its place; played again it is back.
	watchCall(t, a, token, "DELETE", "/api/watch/2", "", 200)
	if got := list(); got != "[1]" {
		t.Fatal("after hiding", got)
	}
	if got := watchCall(t, a, token, "GET", "/api/watch/2", "", 200); got["position"] != 31.0 {
		t.Fatal(got)
	}
	put(2, 45, 300)
	if got := list(); got != "[2 1]" {
		t.Fatal("after playing again", got)
	}
	// The end: at most 3 minutes of a long film count as credits.
	if put(1, 3400, 3600) || !put(1, 3425, 3600) || put(2, 280, 300) || !put(2, 286, 300) {
		t.Fatal("end of a film")
	}
	if got := list(); got != "[]" {
		t.Fatal("finished ones", got)
	}
	shown := map[float64]any{}
	for _, f := range watchCall(t, a, token, "GET", "/api/downloads/all", "", 200)["files"].([]any) {
		file := f.(map[string]any)
		shown[file["id"].(float64)] = file["watched"]
	}
	if shown[1] != 1.0 || shown[3] != 0.25 || shown[5] != nil {
		t.Fatal("bars", shown)
	}
	for _, body := range []string{`{}`, `{"position":-1,"duration":10}`, `{"position":20,"duration":10}`, `{"position":1,"duration":0}`} {
		watchCall(t, a, token, "PUT", "/api/watch/1", body, 400)
	}
	watchCall(t, a, token, "PUT", "/api/watch/99", `{"position":1,"duration":10}`, 404)
	if _, err := a.db.Writer.Exec(`DELETE FROM downloads WHERE id=3`); err != nil {
		t.Fatal(err)
	}
	if got := watchCall(t, a, token, "GET", "/api/watch/3", "", 200); got["known"] != false {
		t.Fatal("kept after the file was deleted", got)
	}
	guest, err := a.sessions.Create(t.Context(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	watchCall(t, a, guest, "GET", "/api/watch", "", 403)
	watchCall(t, a, guest, "PUT", "/api/watch/1", `{"position":1,"duration":10}`, 403)
	for _, f := range watchCall(t, a, guest, "GET", "/api/downloads/all", "", 200)["files"].([]any) {
		if _, there := f.(map[string]any)["watched"]; there {
			t.Fatal("a guest sees what the admin watched")
		}
	}
}
