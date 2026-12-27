package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func automationFile(t *testing.T, a *App, id int, group, kind, name, caption string, size, age int) {
	t.Helper()
	writeDownload(t, a, id, "x/"+name, "x")
	trashExec(t, a, `UPDATE downloads SET group_id=?,group_name='Chat',message_id=?,file_type=?,file_name=?,caption=?,file_size=?,created_at=datetime('now',?) WHERE id=?`,
		group, id, kind, name, caption, size, fmt.Sprintf("-%d days", age), id)
}

func TestAutomations(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	ids := func(query string) string { t.Helper(); return strings.ReplaceAll(trashText(t, a, query), "\n", " ") }
	album := int(call("POST", "/api/albums", `{"name":"Recipes"}`, 200)["id"].(float64))
	search := int(call("POST", "/api/albums", `{"name":"Found","search":{"q":"soup"}}`, 200)["id"].(float64))

	automationFile(t, a, 1, "-1001", "photo", "a.jpg", "Tomato SOUP", 10, 40)
	automationFile(t, a, 2, "-1001", "video", "soup_100%.mp4", "", 900, 40)
	automationFile(t, a, 3, "-1002", "photo", "c.jpg", "soup, sponsored", 10, 40)
	automationFile(t, a, 4, "-1002", "photo", "d.jpg", "", 10, 40)

	rule := func(when, do, more string) string {
		return `{"name":" Soup  files ","enabled":true,"when":{` + when + `},"do":{` + do + `}` + more + `}`
	}
	for _, bad := range []string{
		rule(``, ``, ``), rule(``, `"trash":true,"pin":true`, ``), rule(``, `"pin":true`, `,"days":-1`),
		rule(`"types":["gif"]`, `"pin":true`, ``), rule(`"minSize":5,"maxSize":4`, `"pin":true`, ``),
		rule(``, fmt.Sprintf(`"album":%d`, search), ``), `{"name":" ","do":{"pin":true}}`,
	} {
		call("POST", "/api/automations", bad, 400)
	}
	call("POST", "/api/automations", rule(``, `"album":999`, ``), 404)
	call("PUT", "/api/automations/77", rule(``, `"pin":true`, ``), 404)

	soup := `"words":["soup"],"notWords":["sponsored"]`
	put := fmt.Sprintf(`"album":%d,"pin":true`, album)
	// New files only: it matches two, and does nothing with them.
	seen := call("POST", "/api/automations/preview", rule(soup, put, ``), 200)
	if seen["total"] != 2.0 || seen["now"] != 0.0 || seen["bytes"] != 910.0 || len(seen["files"].([]any)) != 2 {
		t.Fatal(seen)
	}
	id := int(call("POST", "/api/automations", rule(soup, put, ``), 200)["id"].(float64))
	path := fmt.Sprintf("/api/automations/%d", id)
	a.automations.work(ctx)
	if got := ids(`SELECT download_id FROM tgdl_album_files`); got != "" {
		t.Fatal(got)
	}
	automationFile(t, a, 5, "-1002", "photo", "e.jpg", "Soup of the day", 10, 0)
	automationFile(t, a, 6, "-1002", "photo", "f.jpg", "", 10, 0)
	a.automations.work(ctx)
	if got := ids(`SELECT download_id FROM tgdl_album_files`) + "|" + ids(`SELECT id FROM downloads WHERE pinned=1`); got != "5|5" {
		t.Fatal(got)
	}
	// What a picture shows is read after it arrived.
	trashExec(t, a, `INSERT INTO tgdl_picture_texts(download_id,status,date,text,folded,lines,model,error,updated_at) VALUES(6,'done',1,'onion soup','onion soup','[]','','',1)`)
	a.automations.work(ctx)
	// Once only: what somebody took out again stays out.
	trashExec(t, a, `DELETE FROM tgdl_album_files WHERE download_id=5`)
	a.automations.work(ctx)
	if got := ids(`SELECT download_id FROM tgdl_album_files ORDER BY 1`); got != "6" {
		t.Fatal(got)
	}
	// Older files too.
	if seen = call("POST", "/api/automations/preview", rule(soup, put, fmt.Sprintf(`,"existing":true,"id":%d`, id)), 200); seen["now"] != 2.0 || seen["total"] != 4.0 {
		t.Fatal(seen)
	}
	call("PUT", path, rule(soup, put, `,"existing":true`), 200)
	a.automations.work(ctx)
	if got := ids(`SELECT download_id FROM tgdl_album_files ORDER BY 1`); got != "1 2 6" {
		t.Fatal(got)
	}
	// Another thing to do: all of them again.
	if seen = call("POST", "/api/automations/preview", rule(soup, `"tell":true`, fmt.Sprintf(`,"existing":true,"id":%d`, id)), 200); seen["now"] != 4.0 {
		t.Fatal(seen)
	}
	list := call("GET", "/api/automations", "", 200)
	first := list["automations"].([]any)[0].(map[string]any)
	if first["name"] != "Soup files" || first["handled"] != 4.0 || first["lastAt"] == 0.0 || first["problem"] != "" || list["heard"] != false {
		t.Fatal(list)
	}
	call("DELETE", fmt.Sprintf("/api/albums/%d", album), "", 200)
	automationFile(t, a, 7, "-1002", "photo", "g.jpg", "soup", 10, 0)
	a.automations.work(ctx)
	first = call("GET", "/api/automations", "", 200)["automations"].([]any)[0].(map[string]any)
	if first["problem"] != "album" || first["handled"] != 4.0 {
		t.Fatal(first)
	}
	call("DELETE", path, "", 200)
	call("DELETE", path, "", 404)
	if got := ids(`SELECT COUNT(*) FROM tgdl_automation_files`); got != "0" {
		t.Fatal(got)
	}
}

// Old files go to the trash, pinned ones stay, and one that was brought back
// is left alone.
func TestAutomationTrash(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	for id := 1; id <= 450; id++ {
		automationFile(t, a, id, "-1001", "video", fmt.Sprintf("v%d.mp4", id), "", 10, 31)
	}
	trashExec(t, a, `UPDATE downloads SET pinned=1 WHERE id=2`)
	trashExec(t, a, `UPDATE downloads SET created_at=datetime('now','-29 days') WHERE id=3`)
	body := `{"name":"Tidy up","enabled":true,"existing":true,"days":30,"when":{"types":["video"]},"do":{"trash":true}}`
	if seen := watchCall(t, a, token, "POST", "/api/automations/preview", body, 200); seen["now"] != 448.0 || seen["total"] != 449.0 {
		t.Fatal(seen)
	}
	id := watchCall(t, a, token, "POST", "/api/automations", body, 200)["id"]
	a.automations.work(ctx)
	left := func() string {
		return strings.ReplaceAll(trashText(t, a, `SELECT id FROM downloads ORDER BY id`), "\n", " ")
	}
	if left() != "2 3" || trashText(t, a, `SELECT handled FROM tgdl_automations`) != "448" {
		t.Fatal(left())
	}
	if trashFile(a, "x/v1.mp4") != "-" || trashFile(a, "x/v2.mp4") != "x" {
		t.Fatal("files on the disk")
	}
	watchCall(t, a, token, "POST", "/api/trash/restore", `{"ids":[1]}`, 200)
	a.automations.work(ctx)
	// Not even after its settings changed and were changed back.
	watchCall(t, a, token, "PUT", fmt.Sprintf("/api/automations/%v", id), strings.Replace(body, `"trash":true`, `"tell":true`, 1), 200)
	watchCall(t, a, token, "PUT", fmt.Sprintf("/api/automations/%v", id), body, 200)
	a.automations.work(ctx)
	if left() != "1 2 3" {
		t.Fatal(left())
	}
	// Without a trash nothing is deleted.
	trashExec(t, a, `UPDATE downloads SET created_at=datetime('now','-31 days') WHERE id=3`)
	trashOff(t, a)
	a.automations.work(ctx)
	list := watchCall(t, a, token, "GET", "/api/automations", "", 200)["automations"].([]any)
	if left() != "1 2 3" || list[0].(map[string]any)["problem"] != "trash" {
		t.Fatal(left(), list)
	}
	if out := watchCall(t, a, token, "POST", "/api/automations", body, 409); out["code"] != "TRASH_OFF" {
		t.Fatal(out)
	}
}

func TestAutomationForwardAndTell(t *testing.T) {
	a, _ := forwardTestApp(t, map[string]any{"enabled": false})
	ctx := context.Background()
	server, seen := hookServer(t, nil)
	token, err := a.sessions.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	watchCall(t, a, token, "POST", "/api/webhooks", `{"kind":"json","url":"`+server.URL+`","events":{"files":false,"problems":false}}`, 200)
	save := func(body string) {
		t.Helper()
		watchCall(t, a, token, "POST", "/api/automations", body, 200)
	}
	save(`{"name":"Send on","enabled":true,"when":{},"do":{"forward":"-1000000000456","tell":true}}`)
	if watchCall(t, a, token, "GET", "/api/automations", "", 200)["heard"] != true {
		t.Fatal("the webhook takes them")
	}
	automationFile(t, a, 1, "-1000000000123", "photo", "a.jpg", "", 1, 0)
	automationFile(t, a, 2, "-1000000000456", "photo", "b.jpg", "", 1, 0) // from where it would go
	a.automations.work(ctx)
	a.automations.work(ctx)
	if got := trashText(t, a, `SELECT record_id||' '||stage FROM tgdl_forward_queue`); got != "1 manual_direct" {
		t.Fatal(got)
	}
	a.hooks.now = func() time.Time { return time.Now().Add(time.Minute) }
	a.hooks.deliver(ctx, a.hooks.targets[0].ID)
	got := seen()
	if len(got) != 1 || got[0].event != "automation" || !strings.Contains(got[0].body["text"].(string), "Send on: 1 file") || !strings.Contains(got[0].body["text"].(string), "a.jpg") {
		t.Fatal(got)
	}
	// No account to send with: it waits and says so.
	cfg, _ := a.config.Load(ctx)
	cfg["accounts"] = []any{map[string]any{"id": "one"}, map[string]any{"id": "two"}}
	if err := a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	automationFile(t, a, 3, "-1000000000789", "photo", "c.jpg", "", 1, 0)
	a.automations.work(ctx)
	list := watchCall(t, a, token, "GET", "/api/automations", "", 200)["automations"].([]any)
	if first := list[0].(map[string]any); first["problem"] != "account" || first["handled"] != 1.0 {
		t.Fatal(first)
	}
}

// Webhooks from before there were automations hear of them.
func TestAutomationsReachOldWebhooks(t *testing.T) {
	a, _ := hookTestApp(t)
	ctx := context.Background()
	raw, _ := json.Marshal([]map[string]any{{"id": "a", "kind": "ntfy", "enabled": true, "events": map[string]bool{"files": true}}, {"id": "b", "kind": "jellyfin", "enabled": true, "events": map[string]bool{"files": true}}})
	trashExec(t, a, `INSERT OR REPLACE INTO kv(key,value,updated_at) VALUES(?,?,1)`, hooksKey, string(raw))
	if err := a.hooks.load(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.hooks.targets[0].Events["automation"] || a.hooks.targets[1].Events["automation"] {
		t.Fatal(a.hooks.targets)
	}
}
