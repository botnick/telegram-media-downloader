package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

func TestDeletedOnTelegram(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	call := func(path string) map[string]any { t.Helper(); return watchCall(t, a, token, "GET", path, "", 200) }
	for id, group := range map[int]string{1: "-1000000000042", 2: "-1000000000042", 3: "42", 4: "-1000000000043", 5: "777", 6: "888", 7: "-55", 8: "777"} {
		writeDownload(t, a, id, "x/"+string(rune('a'+id))+".jpg", "x")
		message := 9
		if id == 2 || id == 8 {
			message = 10
		}
		trashExec(t, a, `UPDATE downloads SET group_id=?,message_id=?,group_name='Chat '||?,file_type='photo',created_at='2026-01-01 00:00:00' WHERE id=?`, group, message, group, id)
	}
	// 777 is a person account "main" talks to, 888 one of another account.
	trashExec(t, a, `INSERT INTO tgdl_user_peers VALUES('main',1,777,5),('main',1,888,5)`)
	work := `INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,identity,media_type,file_name,file_size,body,created_at,updated_at) VALUES(?,?,'',9,1,?,'photo','',1,x'00',1,1)`
	trashExec(t, a, work, "main", "777", "a")
	trashExec(t, a, work, "second", "888", "b")
	trashExec(t, a, work, "main", "-55", "c")
	trashExec(t, a, work, "main", "-1000000000043", "d")
	if call("/api/albums")["gone"] != nil {
		t.Fatal("a card without files")
	}
	see := func(u tg.UpdateClass) {
		t.Helper()
		if err := a.observeRescueUpdate(ctx, "main", u); err != nil {
			t.Fatal(err)
		}
	}
	gone := func() string {
		return strings.ReplaceAll(trashText(t, a, `SELECT id FROM downloads WHERE gone_at IS NOT NULL ORDER BY id`), "\n", " ")
	}
	see(&tg.UpdateDeleteChannelMessages{ChannelID: 42, Messages: []int{9, 99}})
	if gone() != "1 3" { // 42 is how the oldest versions wrote the channel
		t.Fatal(gone())
	}
	// The same number in another account's chat, or in a channel, is another post.
	see(&tg.UpdateDeleteMessages{Messages: []int{9}})
	if gone() != "1 3 5 7" {
		t.Fatal(gone())
	}
	list := call("/api/downloads/all?gone=1")
	if list["total"] != 4.0 || list["files"].([]any)[0].(map[string]any)["goneAt"] == nil {
		t.Fatal(list)
	}
	if card := call("/api/albums")["gone"].(map[string]any); card["count"] != 4.0 {
		t.Fatal(card)
	}
	if first := call("/api/downloads/all?limit=50")["files"].([]any)[0].(map[string]any); first["id"] != 8.0 || first["goneAt"] != nil {
		t.Fatal(first)
	}

	// Told only when asked for, from then on, and once for a wave.
	clock := time.Now()
	a.alerts.now = func() time.Time { return clock }
	a.hooks.now = a.alerts.now
	check := func() {
		t.Helper()
		if err := a.alerts.checkGone(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check()
	server, seen := hookServer(t, nil)
	watchCall(t, a, token, "POST", "/api/webhooks", `{"kind":"json","url":"`+server.URL+`","events":{"files":false,"gone":true}}`, 200)
	id := a.hooks.targets[0].ID
	clock = clock.Add(time.Minute)
	check()
	trashExec(t, a, `UPDATE downloads SET gone_at=? WHERE id=2`, clock.Add(time.Second).UnixMilli())
	clock = clock.Add(5 * time.Second)
	check()
	if a.hooks.deliver(ctx, id); len(seen()) != 0 {
		t.Fatal("too early", seen())
	}
	trashExec(t, a, `UPDATE downloads SET gone_at=? WHERE id=4`, clock.UnixMilli())
	clock = clock.Add(time.Minute)
	check()
	check()
	a.hooks.deliver(ctx, id)
	got := seen()
	if len(got) != 1 || got[0].event != "gone" || !strings.Contains(got[0].body["text"].(string), "2 post") || !strings.Contains(got[0].body["text"].(string), "Chat -1000000000043: 1") {
		t.Fatal(got)
	}
	if _, over := got[0].body["over"]; over {
		t.Fatal("not a problem")
	}
}
