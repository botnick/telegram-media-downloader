package app

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func waitRelink(t *testing.T, a *App) *relinkJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.relink.mu.Lock()
		j := a.relink.job
		running := j.running()
		a.relink.mu.Unlock()
		if !running {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("relink did not finish")
	return nil
}

func TestRelinkMatchesReviewsAndFills(t *testing.T) {
	a, token := archiveTestApp(t, false)
	ins := func(group string, messageID int64, name string, size int64, kind string, mediaID any) int64 {
		t.Helper()
		res, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_size,file_type,file_path,status,telegram_media_id)
			VALUES(?,?,?,?,?,?,?,'completed',?)`, group, "Archive chat", messageID, name, size, kind, "Archive chat/"+name, mediaID)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	video := ins(archiveGroup, -101, "Holiday Video.mp4", 11, "videos", nil) // name + size
	pic := ins(archiveGroup, -102, "IMG_0001.jpg", 7, "images", nil)         // size only: review
	dup := ins(archiveGroup, -103, "copy of 20.png", 9, "images", nil)       // message 20 already has its entry
	lost := ins(archiveGroup, -104, "gone.pdf", 5, "documents", nil)         // not in history
	have := ins(archiveGroup, 20, "own_20.png", 9, "images", nil)            // linked, no media details
	ins(archiveGroup, -105, "story.mp4", 3, "stories", nil)                  // stories are never relinked
	other := ins("-1000000000777", -1, "elsewhere.jpg", 4, "images", nil)    // another chat, history fails

	relinkHistoryForTest = func(group string) ([]importMedia, error) {
		if group != archiveGroup {
			return nil, errors.New("no access")
		}
		return []importMedia{
			{MessageID: 10, Name: "Holiday Video.mp4", Type: "video", Kind: "document", MediaID: "555", Size: 11, Mime: "video/mp4", TopicID: 3},
			{MessageID: 11, Name: "", Type: "photo", Kind: "photo", MediaID: "777", Size: 7},
			{MessageID: 12, Name: "", Type: "photo", Kind: "photo", MediaID: "778", Size: 7},
			{MessageID: 20, Name: "copy of 20.png", Type: "photo", Kind: "photo", MediaID: "900", Size: 9},
		}, nil
	}
	t.Cleanup(func() { relinkHistoryForTest = nil })

	code, body := importReq(t, a, token, "GET", "/api/maintenance/relink", "")
	if code != 200 || !strings.Contains(body, `"unlinked":5`) {
		t.Fatalf("status %d %s", code, body)
	}
	if code, body = importReq(t, a, token, "POST", "/api/maintenance/relink/scan", `{}`); code != 202 {
		t.Fatalf("scan %d %s", code, body)
	}
	j := waitRelink(t, a)
	if j.State != "ready" || len(j.Chats) != 2 {
		t.Fatalf("scan job %+v", j)
	}
	status := map[int64]string{}
	for _, e := range j.entries {
		status[e.DownloadID] = e.Status
	}
	want := map[int64]string{video: "matched", pic: "review", dup: "duplicate", lost: "not_found", other: "unscanned"}
	for id, s := range want {
		if status[id] != s {
			t.Fatalf("entry %d = %q, want %q (all %v)", id, status[id], s, status)
		}
	}
	if len(status) != len(want) || j.Fillable != 1 {
		t.Fatalf("entries %v fillable %d", status, j.Fillable)
	}
	var errored bool
	for _, c := range j.Chats {
		errored = errored || (c.GroupID == "-1000000000777" && c.State == "error" && c.Error == "no access")
	}
	if !errored {
		t.Fatalf("chats %+v", j.Chats)
	}

	// A pick outside the entry's candidates is refused.
	if code, body = importReq(t, a, token, "POST", "/api/maintenance/relink/apply", `{"picks":[{"downloadId":`+strconv.FormatInt(pic, 10)+`,"messageId":10}]}`); code != 400 {
		t.Fatalf("bad pick %d %s", code, body)
	}
	code, body = importReq(t, a, token, "POST", "/api/maintenance/relink/apply", `{"matched":true,"fill":true,"picks":[{"downloadId":`+strconv.FormatInt(pic, 10)+`,"messageId":12}]}`)
	if code != 202 {
		t.Fatalf("apply %d %s", code, body)
	}
	j = waitRelink(t, a)
	if j.State != "done" || j.Applied.Done != 2 || j.Applied.Filled != 1 || j.Applied.Failed != 0 {
		t.Fatalf("applied %+v", j.Applied)
	}
	row := func(id int64) (mid int64, mediaID, path sql.NullString, topic sql.NullInt64) {
		t.Helper()
		if err := a.db.Reader.QueryRow(`SELECT message_id, telegram_media_id, file_path, topic_id FROM downloads WHERE id=?`, id).Scan(&mid, &mediaID, &path, &topic); err != nil {
			t.Fatal(err)
		}
		return
	}
	if mid, media, path, topic := row(video); mid != 10 || media.String != "555" || path.String != "Archive chat/Holiday Video.mp4" || topic.Int64 != 3 {
		t.Fatalf("video row %d %v %v %v", mid, media, path, topic)
	}
	if mid, media, _, _ := row(pic); mid != 12 || media.String != "778" {
		t.Fatalf("picked row %d %v", mid, media)
	}
	if mid, media, _, _ := row(have); mid != 20 || media.String != "900" {
		t.Fatalf("filled row %d %v", mid, media)
	}
	if mid, _, _, _ := row(dup); mid != -103 {
		t.Fatalf("duplicate was changed: %d", mid)
	}
	// The gallery now offers the message for the relinked file only.
	code, body = importReq(t, a, token, "GET", "/api/downloads/"+archiveGroup+"?limit=50", "")
	if code != 200 || !strings.Contains(body, `"messageId":10`) || !strings.Contains(body, `"messageLink":"unlinked"`) {
		t.Fatalf("gallery %d %s", code, body)
	}
	code, body = importReq(t, a, token, "GET", "/api/maintenance/relink", "")
	if code != 200 || !strings.Contains(body, `"unlinked":3`) || !strings.Contains(body, `"linked":2`) {
		t.Fatalf("after %d %s", code, body)
	}
}

// A message taken meanwhile is skipped, not overwritten.
func TestRelinkSkipsTakenMessage(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	res, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_size,file_type,status) VALUES(?,?,?,?,?,'completed')`, archiveGroup, -7, "a.jpg", 3, "images")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_size,file_type,status) VALUES(?,?,?,?,?,'completed')`, archiveGroup, 5, "b.jpg", 3, "images"); err != nil {
		t.Fatal(err)
	}
	err = a.relinkOne(t.Context(), relinkPair{relinkEntry{DownloadID: id, GroupID: archiveGroup}, importMedia{MessageID: 5, MediaID: "1"}})
	if !errors.Is(err, errRelinkTaken) {
		t.Fatalf("err = %v", err)
	}
}
