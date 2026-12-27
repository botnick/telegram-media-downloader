package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func postMsg(id, date int, album int64, text string) *tg.Message {
	m := archiveMsg(id, date, text)
	m.Media = &tg.MessageMediaPhoto{}
	if album != 0 {
		m.SetGroupedID(album)
	}
	return m
}

func postRow(t *testing.T, a *App, group string, id int, name string, size int) {
	t.Helper()
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_size,file_type,created_at) VALUES(?,'Archive chat',?,?,?,?,'photo',datetime('2026-01-01','+'||?||' minutes'))`,
		group, id, name, "x/"+name, size, id); err != nil {
		t.Fatal(err)
	}
}

func captionOf(t *testing.T, a *App, id int) string {
	t.Helper()
	var text string
	if err := a.db.Reader.QueryRow(`SELECT COALESCE(caption,'') FROM downloads WHERE message_id=?`, id).Scan(&text); err != nil {
		t.Fatal(err)
	}
	return text
}

func galleryNames(t *testing.T, a *App, token, path string) []string {
	t.Helper()
	code, body := archiveGet(t, a, token, path)
	var out struct {
		Files []struct{ Name string }
		Total int
	}
	if err := json.Unmarshal([]byte(body), &out); code != 200 || err != nil {
		t.Fatalf("%s: %d %s", path, code, body)
	}
	names := []string{}
	for _, f := range out.Files {
		names = append(names, f.Name)
	}
	if out.Total != len(names) {
		t.Fatalf("%s: total %d for %v", path, out.Total, names)
	}
	return names
}

func TestPostCaptionsFollowTheMessage(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	ctx := context.Background()
	for id := 1; id <= 4; id++ {
		postRow(t, a, archiveGroup, id, fmt.Sprintf("p%d.jpg", id), 1)
	}
	a.recordPosts(ctx, []tg.MessageClass{postMsg(4, 400, 0, ""), postMsg(3, 300, 77, ""), postMsg(2, 300, 77, "own words"), postMsg(1, 300, 77, "ทริปเชียงใหม่")})
	want := func(texts ...string) {
		t.Helper()
		for i, text := range texts {
			if got := captionOf(t, a, i+1); got != text {
				t.Fatalf("message %d: %q, want %q", i+1, got, text)
			}
		}
	}
	want("ทริปเชียงใหม่", "own words", "own words", "")
	// An edit reaches every file that shows these words, and no other.
	a.recordPosts(ctx, []tg.MessageClass{postMsg(2, 300, 77, "new words")})
	want("ทริปเชียงใหม่", "new words", "new words", "")
	// Words removed: the album's others take over.
	a.recordPosts(ctx, []tg.MessageClass{postMsg(2, 300, 77, "")})
	want("ทริปเชียงใหม่", "ทริปเชียงใหม่", "ทริปเชียงใหม่", "")
	a.recordPosts(ctx, []tg.MessageClass{postMsg(1, 300, 77, "")})
	want("", "", "", "")
	var hits int
	if err := a.db.Reader.QueryRow(`SELECT COUNT(*) FROM tgdl_captions_fts WHERE tgdl_captions_fts MATCH '"เชียงใหม่"'`).Scan(&hits); err != nil || hits != 0 {
		t.Fatalf("removed words still found: %d %v", hits, err)
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_captions_fts(tgdl_captions_fts, rank) VALUES('integrity-check', 1)`); err == nil {
		t.Log("caption index agrees with the library")
	} else if !strings.Contains(err.Error(), "malformed") {
		t.Fatal(err)
	}
}

func TestGallerySearchesCaptionsAndSortsByPost(t *testing.T) {
	a, token := archiveTestApp(t, false)
	ctx := context.Background()
	for id, name := range []string{"", "beach.jpg", "IMG_2.jpg", "ภาพแมวส้ม.jpg", "old.jpg", "2026-05-01.jpg"} {
		if id > 0 {
			postRow(t, a, archiveGroup, id, name, 100-id)
		}
	}
	a.recordPosts(ctx, []tg.MessageClass{postMsg(1, 1767300000, 0, "holiday"), postMsg(2, 1767100000, 0, "แมวกินปลา at the Beach, 50% off"), postMsg(3, 1767400000, 0, "")})
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET posted_at=0 WHERE message_id=4`); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"beach":         {"IMG_2.jpg", "beach.jpg"},
		"แมว":           {"ภาพแมวส้ม.jpg", "IMG_2.jpg"},
		"beach archive": {"IMG_2.jpg", "beach.jpg"}, // caption or name, and chat name
		"beach holiday": {"beach.jpg"},
		"กิ":            {"IMG_2.jpg"},
		`"the beach"`:   {"IMG_2.jpg"},
		"50%":           {"IMG_2.jpg"},
		"026-05":        {"2026-05-01.jpg"}, // inside a name, as typed
		"zebra":         {},
		`"`:             {},
	} {
		got := galleryNames(t, a, token, "/api/downloads/search?order=newest&q="+url.QueryEscape(q))
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", q, got, want)
		}
	}
	if got := galleryNames(t, a, token, "/api/downloads/search?q=beach"); !slices.Equal(got, []string{"beach.jpg", "IMG_2.jpg"}) {
		t.Errorf("best match: %v", got)
	}
	// Files 4 and 5 have no post date and count as posted when downloaded,
	// on 1 January 2026 (1767225600).
	for sort, want := range map[string][]string{
		"":           {"2026-05-01.jpg", "old.jpg", "ภาพแมวส้ม.jpg", "IMG_2.jpg", "beach.jpg"},
		"posted":     {"ภาพแมวส้ม.jpg", "beach.jpg", "2026-05-01.jpg", "old.jpg", "IMG_2.jpg"},
		"posted_asc": {"IMG_2.jpg", "old.jpg", "2026-05-01.jpg", "beach.jpg", "ภาพแมวส้ม.jpg"},
		"size":       {"beach.jpg", "IMG_2.jpg", "ภาพแมวส้ม.jpg", "old.jpg", "2026-05-01.jpg"},
	} {
		for _, path := range []string{"/api/downloads/all?", "/api/downloads/" + archiveGroup + "?", "/api/downloads/all?include=peers&"} {
			if got := galleryNames(t, a, token, path+"sort="+sort); !slices.Equal(got, want) {
				t.Errorf("%s sort %q: %v, want %v", path, sort, got, want)
			}
		}
	}
	if got := galleryNames(t, a, token, "/api/downloads/search?include=peers&sort=posted&q=beach"); !slices.Equal(got, []string{"beach.jpg", "IMG_2.jpg"}) {
		t.Errorf("with peers: %v", got)
	}
}

func TestPostsOfOlderFilesComeFromTheArchive(t *testing.T) {
	a, _ := archiveTestApp(t, true)
	ctx := context.Background()
	a.archiveMessages(ctx, "acct", []tg.MessageClass{postMsg(1, 300, 77, "สวัสดี"), postMsg(2, 300, 77, "")}, newArchiveNames(nil, nil))
	postRow(t, a, archiveGroup, 2, "b.jpg", 1) // the album's words are on a message without a file
	if err := a.postsFromArchive(ctx); err != nil {
		t.Fatal(err)
	}
	var date, album, from int64
	if err := a.db.Reader.QueryRow(`SELECT posted_at,album_id,caption_id FROM downloads`).Scan(&date, &album, &from); err != nil || date != 300 || album != 77 || from != 1 {
		t.Fatalf("%d %d %d %v", date, album, from, err)
	}
	if got := captionOf(t, a, 2); got != "สวัสดี" {
		t.Fatalf("caption %q", got)
	}
}

func TestIngestKeepsThePost(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	ctx := context.Background()
	ingest := func(id int, post download.Post) {
		t.Helper()
		body := fmt.Sprintf("file %d", id)
		item := download.Item{GroupID: archiveGroup, GroupName: "Archive chat", MessageID: int64(id), Name: fmt.Sprintf("%d.bin", id), Type: "document",
			Identity: telegram.MediaIdentity{Kind: "document", ID: fmt.Sprint(id), Size: int64(len(body))}, Post: post}
		if _, err := a.library.Ingest(ctx, item, postBody(body)); err != nil {
			t.Fatal(err)
		}
	}
	// The album's words arrive with its second file.
	first, second := postMsg(1, 300, -77, ""), postMsg(2, 300, -77, "คำบรรยาย")
	ingest(1, a.postOf(archiveGroup, first))
	a.albums.note(second)
	ingest(2, a.postOf(archiveGroup, second))
	ingest(3, a.postOf(archiveGroup, postMsg(3, 300, -77, "")))
	for id := 1; id <= 3; id++ {
		if got := captionOf(t, a, id); got != "คำบรรยาย" {
			t.Fatalf("file %d: %q", id, got)
		}
	}
	// Downloaded again without its post: nothing known is lost.
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_path=NULL WHERE message_id=2`); err != nil {
		t.Fatal(err)
	}
	ingest(2, download.Post{})
	var date int
	if err := a.db.Reader.QueryRow(`SELECT posted_at FROM downloads WHERE message_id=2`).Scan(&date); err != nil || date != 300 || captionOf(t, a, 2) == "" {
		t.Fatalf("post lost: %d %v", date, err)
	}
}

type postBody string

func (b postBody) Download(_ context.Context, _ telegram.MediaIdentity, out io.Writer) error {
	_, err := io.WriteString(out, string(b))
	return err
}

type postTestAccount struct {
	historyTestAccount
	read func([]int) ([]*tg.Message, error)
}

func (a *postTestAccount) ReadMessages(_ context.Context, _ telegram.Dialog, ids []int) ([]*tg.Message, error) {
	return a.read(ids)
}

func TestPostReaderAsksTelegramOnce(t *testing.T) {
	old := postPause
	postPause = time.Hour // the background reader stays out of the way
	defer func() { postPause = old }()
	var asked [][]int
	var refuse error
	read := func(ids []int) ([]*tg.Message, error) {
		asked = append(asked, ids)
		if refuse != nil {
			return nil, refuse
		}
		return []*tg.Message{postMsg(1, 300, 0, "words")}, nil
	}
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		return &postTestAccount{historyTestAccount: historyTestAccount{recoveryTestAccount: recoveryTestAccount{id: c.ID, dialogs: []telegram.Dialog{{ID: archiveGroup, Name: "x", Type: "channel"}}, fixtureAccount: fixtureAccount{handle: handler}}}, read: read}, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	ctx := context.Background()
	skip := map[string]time.Time{}
	postRow(t, a, archiveGroup, 1, "a.jpg", 1)
	postRow(t, a, archiveGroup, 2, "gone.jpg", 1)
	postRow(t, a, archiveGroup, -5, "unlinked.jpg", 1)
	if wait := a.readPosts(ctx, skip); wait != postIdle || len(asked) != 0 {
		t.Fatalf("read without a connected account: %v %v", wait, asked)
	}
	if err := a.startMonitor(ctx); err != nil {
		t.Fatal(err)
	}
	refuse = errors.New("CHANNEL_PRIVATE")
	a.readPosts(ctx, skip)
	if len(asked) == 0 || skip[archiveGroup].IsZero() {
		t.Fatalf("a chat nobody can read is not left alone: %v", asked)
	}
	refuse, asked = nil, nil
	if a.readPosts(ctx, skip); len(asked) != 0 {
		t.Fatal("asked again too soon")
	}
	clear(skip)
	a.readPosts(ctx, skip)
	a.readPosts(ctx, skip)
	if len(asked) != 1 || !slices.Equal(asked[0], []int{2, 1}) {
		t.Fatalf("asked %v", asked)
	}
	if got := captionOf(t, a, 1); got != "words" {
		t.Fatalf("caption %q", got)
	}
	var gone int
	if err := a.db.Reader.QueryRow(`SELECT posted_at FROM downloads WHERE message_id=2`).Scan(&gone); err != nil || gone != 0 {
		t.Fatalf("gone %d %v", gone, err)
	}
}
