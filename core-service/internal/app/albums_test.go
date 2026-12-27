package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestAlbums(t *testing.T) {
	a, token := archiveTestApp(t, false)
	for id := 1; id <= 6; id++ {
		writeDownload(t, a, id, fmt.Sprintf("x/f%d.jpg", id), "x")
	}
	for id, caption := range map[int]string{1: "Fuji #Travel #ญี่ปุ่น", 2: "#travel by train", 3: "#travelling is not it", 4: "https://t.co/a#travel and #2026", 5: "a #ญี่ปุ่น b"} {
		if _, err := a.db.Writer.Exec(`UPDATE downloads SET caption=? WHERE id=?`, caption, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type=CASE id WHEN 2 THEN 'video' ELSE 'photo' END, created_at='2026-01-0'||id`); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	shown := func(query string) string { t.Helper(); return watchIDs(call("GET", "/api/downloads/"+query, "", 200)) }

	made := call("POST", "/api/albums", `{"name":"  Best   shots ","ids":[1,2,3,99]}`, 200)
	if made["name"] != "Best shots" || made["added"] != 3.0 {
		t.Fatal(made)
	}
	best := fmt.Sprint("/api/albums/", made["id"])
	in := fmt.Sprint("&album=", made["id"])
	call("POST", "/api/albums", `{"name":"best shots"}`, 409)
	call("POST", "/api/albums", `{"name":" "}`, 400)
	if got := shown("all?limit=50" + in); got != "[3 2 1]" {
		t.Fatal(got)
	}
	// Inside an album the type tabs, the order and the search still work.
	if shown("all?type=videos"+in) != "[2]" || shown("search?q=fuji"+in) != "[1]" || shown("all?sort=posted_asc"+in) == "[]" {
		t.Fatal("narrowing an album")
	}
	if got := call("POST", best+"/files", `{"ids":[3,4]}`, 200); got["changed"] != 1.0 {
		t.Fatal(got)
	}
	if got := call("POST", best+"/files", `{"ids":[1],"remove":true}`, 200); got["changed"] != 1.0 || shown("all?x=1"+in) != "[4 3 2]" {
		t.Fatal(got)
	}
	if got := call("POST", "/api/albums/containing", `{"ids":[1,2,3]}`, 200)["counts"]; fmt.Sprint(got) != fmt.Sprintf("map[%v:2]", made["id"]) {
		t.Fatal(got)
	}

	tags := []string{}
	for _, tag := range call("GET", "/api/albums/hashtags", "", 200)["tags"].([]any) {
		tag := tag.(map[string]any)
		tags = append(tags, fmt.Sprint(tag["tag"], tag["count"]))
	}
	if got := strings.Join(tags, " "); got != "Travel2 ญี่ปุ่น2 travelling1" && got != "travel2 ญี่ปุ่น2 travelling1" {
		t.Fatal(got)
	}
	if shown("all?tag=TRAVEL") != "[2 1]" || shown("all?tag=%23ญี่ปุ่น&album=0") != "[5 1]" || shown("all?tag=trav") != "[]" {
		t.Fatal("tags")
	}

	saved := call("POST", "/api/albums", `{"name":"Trips","search":{"tag":"#Travel","type":"images"}}`, 200)
	trips := fmt.Sprint("&album=", saved["id"])
	if shown("all?x=1"+trips) != "[1]" || shown("all?type=videos"+trips) != "[]" || shown("search?q=nothing"+trips) != "[]" {
		t.Fatal("saved search")
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET caption='late #travel' WHERE id=6`); err != nil {
		t.Fatal(err)
	}
	call("POST", fmt.Sprintf("/api/albums/%v/files", saved["id"]), `{"ids":[3]}`, 400)
	call("POST", "/api/albums", `{"name":"Nothing","search":{"type":"all"}}`, 400)
	var list []string
	for _, album := range call("GET", "/api/albums", "", 200)["albums"].([]any) {
		album := album.(map[string]any)
		list = append(list, fmt.Sprint(album["name"], album["count"], album["cover"], album["search"] != nil))
	}
	if got := strings.Join(list, " "); got != "Best shots3 4 false Trips2 6 true" {
		t.Fatal(got)
	}

	call("PATCH", best, `{"name":"trips"}`, 409)
	call("PATCH", best, `{"name":"BEST SHOTS"}`, 200)
	if _, err := a.db.Writer.Exec(`DELETE FROM downloads WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	if shown("all?x=1"+in) != "[3 2]" {
		t.Fatal("a deleted file stayed in the album")
	}
	guest, err := a.sessions.Create(t.Context(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	watchCall(t, a, guest, "GET", "/api/albums", "", 200)
	watchCall(t, a, guest, "POST", "/api/albums", `{"name":"x"}`, 403)
	watchCall(t, a, guest, "DELETE", best, "", 403)
	call("DELETE", best, "", 200)
	call("GET", best, "", 404)
	call("GET", "/api/downloads/all?x=1"+in, "", 404)
	if shown("all?x=1") != "[6 5 3 2 1]" {
		t.Fatal("deleting an album touched its files")
	}
}
