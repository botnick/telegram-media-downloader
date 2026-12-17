package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

func TestTelegramMessageLink(t *testing.T) {
	for _, tc := range []struct {
		group, user string
		msg, topic  int64
		want        string
		name        string
	}{
		{"-1001234567890", "", 42, 0, "https://t.me/c/1234567890/42", "private supergroup"},
		{"-1001234567890", "@public_chan", 42, 0, "https://t.me/public_chan/42", "public username"},
		{"-1001234567890", "public_chan", 42, 7, "https://t.me/public_chan/7/42", "public forum topic"},
		{"-1001234567890", "", 42, 7, "https://t.me/c/1234567890/7/42", "private forum topic"},
		{"-1001234567890", "", 42, 1, "https://t.me/c/1234567890/42", "general topic has no segment"},
		{"-1001234567890", "bad name!", 42, 0, "https://t.me/c/1234567890/42", "invalid username falls back"},
		{"-1001234567890", "ab", 42, 0, "https://t.me/c/1234567890/42", "too short username"},
		{"-123456", "", 42, 0, "", "basic group"},
		{"123456", "someone", 42, 0, "", "private chat"},
		{"-1001234567890", "", 0, 0, "", "no message id"},
		{"-1001234567890", "", -5, 0, "", "placeholder id"},
		{"-1001234567890", "", telegram.StoryKeyBase + 3, 0, "", "story key"},
		{"-100", "", 42, 0, "", "empty channel"},
		{"-100abc", "", 42, 0, "", "non numeric"},
		{"-1000123", "", 42, 0, "", "short basic group"},
		{"-1000000000042", "", 42, 0, "https://t.me/c/42/42", "small channel id"},
	} {
		if got := telegramMessageLink(tc.group, tc.user, tc.msg, tc.topic); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func messageDownloadResults(t *testing.T, a *App, body string) []map[string]any {
	t.Helper()
	raw := historyHTTP(t, a, "POST", "/api/messages/download", body)["results"].([]any)
	out := make([]map[string]any, len(raw))
	for i, r := range raw {
		out[i] = r.(map[string]any)
	}
	return out
}

func verifyHTTP(t *testing.T, a *App, id int64) map[string]any {
	t.Helper()
	return historyHTTP(t, a, "POST", "/api/downloads/"+strconv.FormatInt(id, 10)+"/verify", "")
}

func TestMessageDownloadQueueDedupVerifyAndRedownload(t *testing.T) {
	var transfers atomic.Int64
	factory := urlFactory(func(_ context.Context, _ telegram.Dialog, id int) (*telegram.RefreshedMessage, error) {
		return urlMessage(id), nil
	}, func(_ context.Context, _ telegram.Attachment, w io.Writer) error {
		transfers.Add(1)
		_, err := w.Write([]byte("live"))
		return err
	})
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	cfg, _ := a.config.Load(context.Background())
	cfg["groups"] = []any{}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`UPDATE tgdl_queue_state SET paused=1`); err != nil {
		t.Fatal(err)
	}
	const group = "-1000000000042"
	results := messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10},{"groupId":"`+group+`","messageId":10},{"groupId":"`+group+`","messageId":0},{"groupId":"`+group+`","messageId":4294967299}]}`)
	if len(results) != 4 || results[0]["status"] != "queued" || results[0]["ok"] != true {
		t.Fatalf("first item: %v", results)
	}
	if results[1]["code"] != "DUPLICATE" || results[2]["code"] != "NOT_LINKED" || results[3]["code"] != "STORY" {
		t.Fatalf("rejections: %v", results)
	}
	// A second request while the first is still waiting does not queue twice.
	results = messageDownloadResults(t, a, `{"groupId":"`+group+`","messageId":10}`)
	if results[0]["status"] != "already_queued" || results[0]["ok"] != true {
		t.Fatalf("re-request while pending: %v", results)
	}
	var queued int
	if err = a.db.Reader.QueryRow(`SELECT count(*) FROM tgdl_work WHERE message_id=10`).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("work rows=%d %v", queued, err)
	}
	if _, err = a.db.Writer.Exec(`UPDATE tgdl_queue_state SET paused=0`); err != nil {
		t.Fatal(err)
	}
	waitURLWork(t, a, 10)
	if transfers.Load() != 1 {
		t.Fatalf("transfers=%d", transfers.Load())
	}
	var id int64
	var path string
	if err = a.db.Reader.QueryRow(`SELECT id,file_path FROM downloads WHERE group_id=? AND message_id=10`, group).Scan(&id, &path); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`UPDATE downloads SET pinned=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	// Download of a message whose file is on disk: nothing is queued.
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}]}`)
	if results[0]["status"] != "present" || results[0]["ok"] != true || results[0]["id"].(float64) != float64(id) {
		t.Fatalf("present: %v", results)
	}
	v := verifyHTTP(t, a, id)
	if v["status"] != "ok" || v["ok"] != true || v["hashChecked"] != true || v["canRedownload"] != false || v["telegramLink"] != "https://t.me/channel/10" {
		t.Fatalf("verify intact: %v", v)
	}
	// Redownload of an intact file is answered "intact" and not queued.
	var generation int64
	if err = a.db.Reader.QueryRow(`SELECT generation FROM tgdl_work WHERE message_id=10`).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}],"redownload":true}`)
	if results[0]["status"] != "intact" || results[0]["ok"] != true || results[0]["hashChecked"] != true {
		t.Fatalf("redownload intact: %v", results)
	}
	// Without a stored SHA-256, a file of Telegram's size counts as intact.
	var hash string
	if err = a.db.Reader.QueryRow(`SELECT file_hash FROM downloads WHERE id=?`, id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`UPDATE downloads SET file_hash=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}],"redownload":true}`)
	if results[0]["status"] != "intact" || results[0]["hashChecked"] != false {
		t.Fatalf("redownload intact without hash: %v", results)
	}
	if _, err = a.db.Writer.Exec(`UPDATE downloads SET file_hash=? WHERE id=?`, hash, id); err != nil {
		t.Fatal(err)
	}
	var after int64
	if err = a.db.Reader.QueryRow(`SELECT generation FROM tgdl_work WHERE message_id=10`).Scan(&after); err != nil || after != generation || transfers.Load() != 1 {
		t.Fatalf("intact file was queued: generation %d->%d transfers=%d %v", generation, after, transfers.Load(), err)
	}
	abs := filepath.Join(a.dataDir, "downloads", path)
	// Same size, other bytes: only the hash can tell.
	if err = os.WriteFile(abs, []byte("dead"), 0o600); err != nil {
		t.Fatal(err)
	}
	v = verifyHTTP(t, a, id)
	if v["status"] != "hash_mismatch" || v["ok"] != false || v["canRedownload"] != true {
		t.Fatalf("verify corrupt: %v", v)
	}
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}],"redownload":true}`)
	if results[0]["status"] != "queued" || results[0]["verify"] != "hash_mismatch" {
		t.Fatalf("redownload corrupt: %v", results)
	}
	waitURLWork(t, a, 10)
	if transfers.Load() != 2 {
		t.Fatalf("corrupt file not fetched again: %d", transfers.Load())
	}
	var id2, pinned int64
	var path2 string
	var rows int
	if err = a.db.Reader.QueryRow(`SELECT id,file_path,pinned,(SELECT count(*) FROM downloads WHERE group_id=? AND message_id=10) FROM downloads WHERE group_id=? AND message_id=10`, group, group).Scan(&id2, &path2, &pinned, &rows); err != nil {
		t.Fatal(err)
	}
	if id2 != id || pinned != 1 || rows != 1 || path2 == path {
		t.Fatalf("row not repaired in place: id %d->%d pinned=%d rows=%d path %q->%q", id, id2, pinned, rows, path, path2)
	}
	if data, err := os.ReadFile(filepath.Join(a.dataDir, "downloads", path2)); err != nil || string(data) != "live" {
		t.Fatalf("new file %q %v", data, err)
	}
	if v = verifyHTTP(t, a, id); v["status"] != "ok" {
		t.Fatalf("verify after redownload: %v", v)
	}
	// Truncated and missing files.
	abs2 := filepath.Join(a.dataDir, "downloads", path2)
	if err = os.WriteFile(abs2, []byte("li"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v = verifyHTTP(t, a, id); v["status"] != "size_mismatch" || v["expectedSize"].(float64) != 4 || v["size"].(float64) != 2 || v["canRedownload"] != true {
		t.Fatalf("verify truncated: %v", v)
	}
	if err = os.Remove(abs2); err != nil {
		t.Fatal(err)
	}
	if v = verifyHTTP(t, a, id); v["status"] != "missing" || v["canRedownload"] != true {
		t.Fatalf("verify missing: %v", v)
	}
	// A missing file: Redownload queues it and the library fetches it.
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}],"redownload":true}`)
	if results[0]["status"] != "queued" || results[0]["verify"] != "missing" {
		t.Fatalf("redownload missing: %v", results)
	}
	waitURLWork(t, a, 10)
	if transfers.Load() != 3 {
		t.Fatalf("missing file not fetched: %d", transfers.Load())
	}
	if v = verifyHTTP(t, a, id); v["status"] != "ok" {
		t.Fatalf("verify after redownload: %v", v)
	}
	// A plain download of a missing file queues it too.
	var path3 string
	if err = a.db.Reader.QueryRow(`SELECT file_path FROM downloads WHERE id=?`, id).Scan(&path3); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(a.dataDir, "downloads", path3)); err != nil {
		t.Fatal(err)
	}
	results = messageDownloadResults(t, a, `{"items":[{"groupId":"`+group+`","messageId":10}]}`)
	if results[0]["status"] != "queued" {
		t.Fatalf("download missing: %v", results)
	}
	waitURLWork(t, a, 10)
	if transfers.Load() != 4 {
		t.Fatalf("missing file not fetched: %d", transfers.Load())
	}
	if v = verifyHTTP(t, a, id); v["status"] != "ok" {
		t.Fatalf("verify after download: %v", v)
	}
}

func TestDownloadVerifyEntriesWithoutLocalFile(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_name,file_size,file_type,file_path) VALUES
		(1,'-123',5,'a.jpg',4,'photo',NULL),
		(2,'-1000000000009',6,'b.jpg',4,'photo','_clusterref/peer/b.jpg'),
		(3,'-1000000000009',-7,'c.jpg',4,'photo','gone/c.jpg'),
		(4,'-1000000000009',8,'d.jpg',0,'photo','empty/d.jpg')`); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(a.downloadsDir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(a.downloadsDir, "empty", "d.jpg"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64][2]any{1: {"not_local", true}, 2: {"remote", false}, 3: {"missing", false}, 4: {"empty", true}} {
		v := verifyHTTP(t, a, id)
		if v["status"] != want[0] || v["canRedownload"] != want[1] {
			t.Errorf("row %d: %v", id, v)
		}
	}
	// Basic groups have no t.me link; unlinked rows neither.
	if v := verifyHTTP(t, a, 1); v["telegramLink"] != nil {
		t.Fatalf("basic group link: %v", v)
	}
	if v := verifyHTTP(t, a, 4); v["telegramLink"] != "https://t.me/c/9/8" {
		t.Fatalf("channel link: %v", v)
	}
	token, _ := a.sessions.Create(context.Background(), "admin")
	if rec := requestPurge(a, token, "POST", "/api/downloads/999/verify", ""); rec.Code != 404 {
		t.Fatalf("unknown id: %d", rec.Code)
	}
}

func TestTelegramLinkOnConversationAndGallery(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cfg, _ := a.config.Load(context.Background())
	cfg["groups"] = []any{map[string]any{"id": "-1000000000077", "name": "Pub", "username": "pubchan", "enabled": false}}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,text,topic_id,archived_at) VALUES
		('-1000000000077',5,100,'hi',9,1),('-1000000000078',6,100,'yo',NULL,1),('-55',7,100,'basic',NULL,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_size,file_type,file_path) VALUES
		('-1000000000077',5,'a.jpg',4,'photo','Pub/images/a.jpg'),('-55',7,'b.jpg',4,'photo','x/images/b.jpg')`); err != nil {
		t.Fatal(err)
	}
	for group, want := range map[string]any{"-1000000000077": "https://t.me/pubchan/9/5", "-1000000000078": "https://t.me/c/78/6", "-55": nil} {
		msgs := historyHTTP(t, a, "GET", "/api/chats/"+group+"/messages", "")["messages"].([]any)
		if len(msgs) != 1 || msgs[0].(map[string]any)["telegramLink"] != want {
			t.Errorf("%s: %v", group, msgs)
		}
	}
	files := historyHTTP(t, a, "GET", "/api/downloads/all", "")["files"].([]any)
	links := map[any]any{}
	for _, f := range files {
		m := f.(map[string]any)
		links[m["groupId"]] = m["telegramLink"]
	}
	if links["-1000000000077"] != "https://t.me/pubchan/5" || links["-55"] != nil || len(links) != 2 {
		t.Fatalf("gallery links: %v", links)
	}
}
