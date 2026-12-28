package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/store"
)

const unseenGroupA = "-1000000000555"
const unseenGroupB = "-1000000000999"

func unseenInsertDownload(t *testing.T, a *App, group string, msg int, kind string) {
	t.Helper()
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_size,file_type,file_path) VALUES(?,?,?,?,?,?,?)`,
		group, "G", msg, "f", 1, kind, "/x/f"+kind); err != nil {
		t.Fatal(err)
	}
}

func unseenInsertMessage(t *testing.T, a *App, group string, msg int, archivedAt int64, service, deleted bool) {
	t.Helper()
	var svc, del any
	if service {
		svc = "pinned"
	}
	if deleted {
		del = archivedAt
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,text,service,deleted_at,archived_at) VALUES(?,?,?,?,?,?,?)`,
		group, msg, 1000, "hi", svc, del, archivedAt); err != nil {
		t.Fatal(err)
	}
}

func unseenFetch(t *testing.T, a *App, token string) map[string]unseenCounts {
	t.Helper()
	code, body := archiveGet(t, a, token, "/api/chats/unseen")
	if code != 200 {
		t.Fatalf("unseen=%d %s", code, body)
	}
	var out struct {
		Groups map[string]unseenCounts `json:"groups"`
		Cursor unseenCursor            `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Cursor.Media <= 0 && len(out.Groups) > 0 {
		t.Fatalf("cursor missing: %s", body)
	}
	return out.Groups
}

func unseenPost(t *testing.T, a *App, token, path, body string) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w.Code
}

func TestUnseenCountsPerTypeAndUpgradeBaseline(t *testing.T) {
	a, token := archiveTestApp(t, true)
	// A fresh database: the baseline is at the (empty) end of the library.
	if got := unseenFetch(t, a, token); len(got) != 0 {
		t.Fatalf("fresh library has badges: %+v", got)
	}
	now := time.Now().UnixMilli() + 5000
	for i, kind := range []string{"photo", "photo", "sticker", "video", "audio", "document", "stories"} {
		unseenInsertDownload(t, a, unseenGroupA, 100+i, kind)
	}
	unseenInsertDownload(t, a, unseenGroupB, 1, "video")
	unseenInsertMessage(t, a, unseenGroupA, 1, now, false, false)
	unseenInsertMessage(t, a, unseenGroupA, 2, now, false, false)
	unseenInsertMessage(t, a, unseenGroupA, 3, now, true, false)    // service: never counted
	unseenInsertMessage(t, a, unseenGroupA, 4, now, false, true)    // deleted: excluded
	unseenInsertMessage(t, a, unseenGroupA, 100, now, false, false) // has a file: counted as the file
	// A row without a file on disk is not part of the library.
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_type,file_path) VALUES(?,?,?,NULL)`, unseenGroupA, 500, "video"); err != nil {
		t.Fatal(err)
	}

	got := unseenFetch(t, a, token)
	want := unseenCounts{Messages: 2, Photos: 3, Videos: 1, Audio: 1, Files: 2, Total: 9}
	if got[unseenGroupA] != want {
		t.Fatalf("group A = %+v, want %+v", got[unseenGroupA], want)
	}
	if got[unseenGroupB] != (unseenCounts{Videos: 1, Total: 1}) {
		t.Fatalf("group B = %+v", got[unseenGroupB])
	}

	// Upgrade: an existing library is "seen up to now" once the migration
	// writes the baseline. Simulate an older database without the table.
	if _, err := a.db.Writer.Exec(`DROP TABLE tgdl_chat_seen`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RunMigrations(context.Background(), a.db.Writer); err != nil {
		t.Fatal(err)
	}
	if got := unseenFetch(t, a, token); len(got) != 0 {
		t.Fatalf("upgrade flagged existing content: %+v", got)
	}
	// New content after the upgrade counts, including a brand-new chat.
	unseenInsertDownload(t, a, "-1000000000777", 1, "photo")
	unseenInsertMessage(t, a, unseenGroupA, 50, now+10000, false, false)
	got = unseenFetch(t, a, token)
	if got["-1000000000777"] != (unseenCounts{Photos: 1, Total: 1}) || got[unseenGroupA] != (unseenCounts{Messages: 1, Total: 1}) {
		t.Fatalf("after upgrade: %+v", got)
	}
}

func TestUnseenMarkSeenScopesAndAll(t *testing.T) {
	a, token := archiveTestApp(t, true)
	now := time.Now().UnixMilli() + 5000
	unseenInsertDownload(t, a, unseenGroupA, 1, "photo")
	unseenInsertDownload(t, a, unseenGroupB, 1, "video")
	unseenInsertMessage(t, a, unseenGroupA, 7, now, false, false)
	unseenInsertMessage(t, a, unseenGroupB, 7, now, false, false)

	if code := unseenPost(t, a, token, "/api/chats/"+unseenGroupA+"/seen", `{"scope":"bogus"}`); code != 400 {
		t.Fatalf("bad scope=%d", code)
	}
	// Media only: the message badge stays.
	if code := unseenPost(t, a, token, "/api/chats/"+unseenGroupA+"/seen", `{"scope":"media"}`); code != 200 {
		t.Fatalf("seen media=%d", code)
	}
	got := unseenFetch(t, a, token)
	if got[unseenGroupA] != (unseenCounts{Messages: 1, Total: 1}) {
		t.Fatalf("after media seen: %+v", got[unseenGroupA])
	}
	if got[unseenGroupB].Total != 2 {
		t.Fatalf("other chat changed: %+v", got[unseenGroupB])
	}
	if code := unseenPost(t, a, token, "/api/chats/"+unseenGroupA+"/seen", `{"scope":"messages"}`); code != 200 {
		t.Fatalf("seen messages=%d", code)
	}
	if got := unseenFetch(t, a, token); got[unseenGroupA].Total != 0 {
		t.Fatalf("chat A still unseen: %+v", got)
	}
	// A cursor never moves back, and a client cursor cannot run ahead.
	if err := a.markSeen(context.Background(), unseenGroupA, "all", unseenCursor{Media: 1, Messages: 1}); err != nil {
		t.Fatal(err)
	}
	if got := unseenFetch(t, a, token); got[unseenGroupA].Total != 0 {
		t.Fatalf("cursor moved back: %+v", got)
	}
	// An upTo cursor from the page keeps later arrivals unseen.
	var shown unseenCursor
	if err := a.db.Reader.QueryRow(`SELECT MAX(id) FROM downloads`).Scan(&shown.Media); err != nil {
		t.Fatal(err)
	}
	unseenInsertDownload(t, a, unseenGroupB, 2, "audio")
	if code := unseenPost(t, a, token, "/api/chats/"+unseenGroupB+"/seen", `{"scope":"media","upTo":{"media":`+jsonInt(shown.Media)+`}}`); code != 200 {
		t.Fatal(code)
	}
	if got := unseenFetch(t, a, token); got[unseenGroupB] != (unseenCounts{Messages: 1, Audio: 1, Total: 2}) {
		t.Fatalf("upTo: %+v", got[unseenGroupB])
	}
	// Seen-all clears every chat, including chats without a row yet.
	unseenInsertDownload(t, a, "-1000000000777", 1, "document")
	if code := unseenPost(t, a, token, "/api/chats/seen-all", ``); code != 200 {
		t.Fatalf("seen-all=%d", code)
	}
	if got := unseenFetch(t, a, token); len(got) != 0 {
		t.Fatalf("after seen-all: %+v", got)
	}
	// Seen state is in the database: a new chat row starts from the
	// baseline, not from zero.
	if err := a.markSeen(context.Background(), "-1000000000888", "media", unseenCursor{}); err != nil {
		t.Fatal(err)
	}
	var msgCursor int64
	if err := a.db.Reader.QueryRow(`SELECT messages_seen_at FROM tgdl_chat_seen WHERE group_id='-1000000000888'`).Scan(&msgCursor); err != nil || msgCursor < now {
		t.Fatalf("new row message cursor=%d err=%v", msgCursor, err)
	}
}

func TestUnseenRoutesAreAdminOnly(t *testing.T) {
	a, _ := archiveTestApp(t, true)
	guest, err := a.sessions.Create(context.Background(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := archiveGet(t, a, guest, "/api/chats/unseen"); code != 403 {
		t.Fatalf("guest GET=%d", code)
	}
	if code := unseenPost(t, a, guest, "/api/chats/seen-all", `{}`); code != 403 {
		t.Fatalf("guest POST=%d", code)
	}
}

func jsonInt(v int64) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// Reading a conversation takes away what was scrolled past, file or not, and
// only that; marking as unread brings it back.
func TestUnseenReading(t *testing.T) {
	a, token := archiveTestApp(t, true)
	base := time.Now().UnixMilli()
	arrive := func(msg int, at int64, kind string) {
		t.Helper()
		if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,text,archived_at) VALUES(?,?,?,?,?)`, unseenGroupA, msg, readingPlace(int64(msg))+5_000_000_000, "hi", base+at); err != nil {
			t.Fatal(err)
		}
		if kind != "" {
			unseenInsertDownload(t, a, unseenGroupA, msg, kind)
		}
	}
	check := func(what string, messages, photos int64, first int) {
		t.Helper()
		if got := unseenFetch(t, a, token)[unseenGroupA]; got.Messages != messages || got.Photos != photos || got.Total != messages+photos {
			t.Errorf("%s: %+v, want %d messages and %d photos", what, got, messages, photos)
		}
		code, body := archiveGet(t, a, token, "/api/chats/"+unseenGroupA+"/messages?unseen=1&limit=4")
		var page struct {
			FirstUnseen int
			Cursor      unseenCursor
			Messages    []struct{ ID int }
			Jump        *struct{ Anchor int }
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil || code != 200 {
			t.Fatalf("%s: %d %s", what, code, body)
		}
		if page.FirstUnseen != first || (first > 0) != (page.Jump != nil) || first > 0 && page.Jump.Anchor != first || page.Cursor.Messages < base {
			t.Errorf("%s: opens at %d, want %d: %s", what, page.FirstUnseen, first, body)
		}
	}
	post := func(path, body string, want int) {
		t.Helper()
		if code := unseenPost(t, a, token, "/api/chats/"+unseenGroupA+path, body); code != want {
			t.Fatalf("%s %s = %d", path, body, code)
		}
	}
	post("/unseen", ``, 404) // nothing here
	for i := 1; i <= 10; i++ {
		kind := ""
		if i%5 == 0 {
			kind = "photo"
		}
		arrive(100+i, 1000, kind)
	}
	time.Sleep(5 * time.Millisecond)
	base -= 2000 // the clock is past them
	if _, err := a.db.Writer.Exec(`UPDATE tgdl_chat_messages SET archived_at=archived_at-2000; UPDATE tgdl_chat_seen SET messages_seen_at=?`, base-10000); err != nil {
		t.Fatal(err)
	}
	check("all new", 8, 2, 101)
	post("/seen", `{"message":106}`, 200)
	check("read six", 3, 1, 107)
	post("/seen", `{"message":103}`, 200)
	check("scrolled back", 3, 1, 107)
	arrive(111, 1500, "")
	arrive(50, 1500, "photo") // a backfill
	check("later ones", 4, 2, 50)
	post("/seen", `{"message":50}`, 200) // 107 is not read yet: nothing can say so
	check("the older one too early", 4, 2, 50)
	post("/seen", `{"message":111}`, 200)
	check("the end", 0, 0, 0)
	now := time.Now().UnixMilli() + 2 - base
	arrive(51, now, "")
	arrive(2_000_000_005, now, "")
	time.Sleep(5 * time.Millisecond)
	check("older than all", 2, 0, 2_000_000_005)
	post("/seen", `{"message":2000000005}`, 200)
	check("the oldest", 1, 0, 51)
	post("/seen", `{"message":51}`, 200)
	check("nothing left", 0, 0, 0)

	post("/unseen", ``, 200)
	check("the last one", 1, 0, 111)
	post("/unseen", `{"message":105}`, 200)
	check("from here on", 5, 2, 105)
	post("/seen", `{"message":109}`, 200)
	check("read again", 1, 1, 110)
	post("/seen", `{"scope":"messages"}`, 200)
	check("messages only", 0, 1, 110)
	post("/seen", `{}`, 200)
	check("all", 0, 0, 0)
	unseenInsertDownload(t, a, unseenGroupA, 3, "stories")
	post("/seen", `{"message":111}`, 200)
	if got := unseenFetch(t, a, token)[unseenGroupA]; got.Files != 1 {
		t.Errorf("a story was not in the conversation: %+v", got)
	}
}
