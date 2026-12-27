package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func ruleMessage(id int, album int64, text, name, mime string, size int64, seconds float64) *tg.Message {
	doc := &tg.Document{ID: int64(id), DCID: 2, Size: size, MimeType: mime}
	if name != "" {
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeFilename{FileName: name})
	}
	if seconds > 0 {
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeVideo{Duration: seconds, W: 10, H: 10})
	}
	m := &tg.Message{ID: id, Message: text, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: doc}}
	if album != 0 {
		m.SetGroupedID(album)
	}
	return m
}

func verdict(t *testing.T, a *App, rules string, message *tg.Message) string {
	t.Helper()
	var raw any
	if err := json.Unmarshal([]byte(rules), &raw); err != nil {
		t.Fatal(err)
	}
	clean, err := normalizedRules(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"groups": []any{map[string]any{"id": "-1000000000042", "name": "Rules", "enabled": true, "rules": clean}}}
	_, reason, err := a.monitorVerdict(context.Background(), cfg, "one", message, nil)
	if err != nil {
		t.Fatal(err)
	}
	return reason
}

func TestDownloadRulesPickMessages(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	movie := ruleMessage(1, 0, "New Movie EP.12 #drama", "Show.S01.MKV", "video/x-matroska", 700<<20, 1500.4)
	recorded := ruleMessage(2, 0, "", "", "video/mp4", 5<<20, 12)
	zip := ruleMessage(3, 0, "ขายน้ําหอม โฆษณา", "a.tar.gz", "application/gzip", 10, 0)
	for _, tc := range []struct {
		rules   string
		message *tg.Message
		want    string
	}{
		{`{"words":["movie"]}`, movie, ""},
		{`{"words":["s01"]}`, movie, ""}, // the file name counts
		{`{"words":["film","#DRAMA"]}`, movie, ""},
		{`{"words":["film"]}`, movie, rejectWords},
		{`{"words":["film"]}`, recorded, rejectWords},
		{`{"words":["document_2"]}`, recorded, rejectWords}, // our own name is not the sender's
		{`{"words":["/ep\\.(1[0-9])\\b/"]}`, movie, ""},
		{`{"words":["/^ep/"]}`, movie, rejectWords},
		{`{"words":["movie"],"notWords":["drama"]}`, movie, rejectNotWords},
		{`{"notWords":["น้ำหอม"]}`, zip, rejectNotWords},
		{`{"extensions":[".MKV"]}`, movie, ""},
		{`{"extensions":["mp4"]}`, movie, rejectExtension},
		{`{"extensions":["mp4"]}`, recorded, ""},
		{`{"extensions":["mp4"],"extensionMode":"skip"}`, recorded, rejectExtension},
		{`{"extensions":["tar.gz"]}`, zip, ""},
		{`{"minSize":10485760}`, recorded, rejectSize},
		{`{"maxSize":10485760}`, recorded, ""},
		{`{"minSize":1048576,"maxSize":10485760}`, movie, rejectSize},
		{`{"minSeconds":60}`, recorded, rejectLength},
		{`{"maxSeconds":1500}`, movie, ""}, // 1500.4 s
		{`{"maxSeconds":1499}`, movie, rejectLength},
		{`{"minSeconds":60}`, zip, ""}, // no length to judge
	} {
		if got := verdict(t, a, tc.rules, tc.message); got != tc.want {
			t.Errorf("%s on %d: %q, want %q", tc.rules, tc.message.ID, got, tc.want)
		}
	}
	// A link the user asked for is not held back by the rules.
	cfg := map[string]any{"groups": []any{map[string]any{"id": "-1000000000042", "rules": map[string]any{"words": []any{"film"}}}}}
	if _, reason, err := a.monitorVerdict(engine.WithOrigin(context.Background(), "url"), cfg, "one", movie, nil); err != nil || reason != "" {
		t.Fatalf("link: %q %v", reason, err)
	}
}

func TestDownloadRulesJudgeAnAlbumAsOne(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	photo := func(id int, album int64, text string) *tg.Message {
		return ruleMessage(id, album, text, "", "image/png", 100, 0)
	}
	first, second, third := photo(10, 7, "Holiday in Phuket"), photo(11, 7, ""), photo(12, 7, "")
	calls := 0
	a.albums.fetch = func(context.Context, string, *tg.Message) ([]*tg.Message, error) {
		calls++
		return []*tg.Message{first, second, third}, nil
	}
	// A backfill meets the last message first; the caption is on the first.
	for _, m := range []*tg.Message{third, second, first} {
		if got := verdict(t, a, `{"words":["phuket"]}`, m); got != "" {
			t.Errorf("message %d: %q", m.ID, got)
		}
		if got := verdict(t, a, `{"notWords":["phuket"]}`, m); got != rejectNotWords {
			t.Errorf("message %d not refused: %q", m.ID, got)
		}
	}
	if calls != 1 {
		t.Fatalf("%d requests for one album", calls)
	}
	// An edited caption counts at once.
	if got := verdict(t, a, `{"words":["samui"]}`, photo(10, 7, "Holiday in Samui")); got != "" {
		t.Fatalf("edited caption: %q", got)
	}
	if got := verdict(t, a, `{"words":["samui"]}`, third); got != "" {
		t.Fatalf("edited caption, other message: %q", got)
	}

	// Albums inside a page need no request; the one cut by its edge does.
	calls = 0
	a.albums.page([]tg.MessageClass{photo(29, 0, ""), photo(28, 8, ""), photo(27, 8, "cats"), photo(26, 0, ""), photo(25, 9, "")}, false)
	if got := verdict(t, a, `{"words":["cats"]}`, photo(28, 8, "")); got != "" || calls != 0 {
		t.Fatalf("album in the page: %q, %d requests", got, calls)
	}
	a.albums.fetch = func(context.Context, string, *tg.Message) ([]*tg.Message, error) {
		calls++
		return nil, errors.New("offline")
	}
	// An unknown caption costs no file, and is not asked for again at once.
	for range 3 {
		if got := verdict(t, a, `{"words":["cats"]}`, photo(25, 9, "")); got != "" {
			t.Fatalf("unknown caption: %q", got)
		}
	}
	if calls != 1 {
		t.Fatalf("%d requests while offline", calls)
	}
}

func TestDownloadRulesAreCheckedWhenSaved(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	put := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, "/api/groups/-1000000000042", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w
	}
	saved := func() string {
		cfg, err := a.config.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(urlGroup(cfg, "-1000000000042")["rules"])
		return string(out)
	}
	bad := []string{`[]`, `{"words":"a"}`, `{"words":[1]}`, `{"words":["/(/"]}`, `{"extensions":["a b"]}`, `{"extensionMode":"all"}`, `{"minSize":-1}`, `{"maxSize":"5"}`, `{"minSize":10,"maxSize":5}`, `{"minSeconds":10,"maxSeconds":5}`}
	for _, rules := range bad { // a chat that is not in the list yet
		if w := put(`{"name":"Rules","rules":` + rules + `}`); w.Code != 400 {
			t.Errorf("%s accepted for a new chat: %d", rules, w.Code)
		}
	}
	if w := put(`{"name":"Rules","rules":{"words":[" cat ","cat",""],"extensions":[".MP4","mp4"],"extensionMode":"only","minSize":0,"maxSize":null}}`); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if got := saved(); got != `{"extensions":["mp4"],"words":["cat"]}` {
		t.Fatalf("saved %s", got)
	}
	for _, rules := range bad {
		if w := put(`{"rules":` + rules + `}`); w.Code != 400 {
			t.Errorf("%s accepted: %d", rules, w.Code)
		}
	}
	if w := put(`{"enabled":true}`); w.Code != 200 || saved() != `{"extensions":["mp4"],"words":["cat"]}` {
		t.Fatalf("another setting changed the rules: %s", saved())
	}
	if w := put(`{"rules":{"words":[]}}`); w.Code != 200 || saved() != "null" {
		t.Fatalf("not cleared: %d %s", w.Code, saved())
	}
}

func TestQueuedWorkRechecksRules(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"] = []any{map[string]any{"id": "-1000000000042", "name": "Rules", "enabled": true, "rules": map[string]any{"maxSize": 5}}}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	work := &engine.Work{ID: 1, MessageID: 12, AccountID: "one", GroupID: "-1000000000042", GroupName: "Rules", Origin: "live"}
	if err := a.ingestWork(ctx, work, ruleMessage(12, 0, "", "a.zip", "application/zip", 6, 0), nil); err != engine.ErrFiltered {
		t.Fatalf("err=%v, want ErrFiltered", err)
	}
}

func TestRulesTestShowsTheLatestMessagesWithoutSaving(t *testing.T) {
	var transfers atomic.Int64
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		if r.OffsetID != 0 {
			if r.OffsetID != 20 {
				return telegram.HistoryPage{}, fmt.Errorf("offset %d", r.OffsetID)
			}
			return telegram.HistoryPage{Entities: &tg.Updates{}, Done: true, Messages: []tg.MessageClass{ruleMessage(5, 0, "old cat", "c.pdf", "application/pdf", 9, 0)}, NextOffset: 5}, nil
		}
		return telegram.HistoryPage{Entities: &tg.Updates{}, NextOffset: 20, Messages: []tg.MessageClass{
			ruleMessage(23, 0, "a cat", "a.pdf", "application/pdf", 9, 0),
			&tg.Message{ID: 22, Message: "only text", PeerID: &tg.PeerChannel{ChannelID: 42}},
			&tg.MessageService{ID: 21, PeerID: &tg.PeerChannel{ChannelID: 42}, Action: &tg.MessageActionEmpty{}},
			ruleMessage(20, 0, strings.Repeat("ก", 300), "b.mp4", "video/mp4", 9, 3),
		}}, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	before, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := json.Marshal(before)
	out := historyHTTP(t, a, "POST", "/api/groups/-1000000000042/rules/test", `{"rules":{"words":["cat"]},"filters":{"files":true,"videos":true}}`)
	items := out["items"].([]any)
	if out["scanned"] != 5.0 || out["media"] != 3.0 || out["passed"] != 2.0 || len(items) != 3 {
		t.Fatalf("%v", out)
	}
	second := items[1].(map[string]any)
	if second["reason"] != rejectWords || second["pass"] != false || second["name"] != "b.mp4" || len([]rune(second["text"].(string))) != rulesTestTextLen+1 {
		t.Fatalf("%v", second)
	}
	out = historyHTTP(t, a, "POST", "/api/groups/-1000000000042/rules/test", `{"rules":null,"filters":{"videos":false,"files":true}}`)
	if out["passed"] != 2.0 || out["items"].([]any)[1].(map[string]any)["reason"] != rejectType {
		t.Fatalf("%v", out)
	}
	after, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if now, _ := json.Marshal(after); string(now) != string(saved) {
		t.Fatalf("the test changed the settings:\n%s\n%s", saved, now)
	}
	var work int
	if err := a.db.Reader.QueryRow(`SELECT count(*) FROM tgdl_work`).Scan(&work); err != nil || work != 0 || transfers.Load() != 0 {
		t.Fatalf("queued %d, transfers %d, %v", work, transfers.Load(), err)
	}
}

func TestBackfillFollowsRulesAcrossAPageEdge(t *testing.T) {
	var transfers atomic.Int64
	caption := ruleMessage(9, 5, "keep this", "", "image/png", 4, 0)
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		if r.OffsetID == 0 {
			return telegram.HistoryPage{Entities: &tg.Updates{}, NextOffset: 10, Messages: []tg.MessageClass{ruleMessage(11, 0, "other", "", "image/png", 4, 0), ruleMessage(10, 5, "", "", "image/png", 4, 0)}}, nil
		}
		return telegram.HistoryPage{Entities: &tg.Updates{}, NextOffset: 9, Done: true, Messages: []tg.MessageClass{caption}}, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	a.albums.fetch = func(_ context.Context, _ string, m *tg.Message) ([]*tg.Message, error) {
		return []*tg.Message{caption, m}, nil
	}
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"].([]any)[0].(map[string]any)["rules"] = map[string]any{"words": []any{"keep"}}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	job := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0}`)
	if j := historyFinished(t, a, job["jobId"].(string)); j.State != "done" || j.Processed != 3 || j.Downloaded != 2 {
		t.Fatalf("job %+v", j)
	}
}

func TestDownloadHoursAreValidatedAndApplied(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, bad := range []string{`1`, `{"enabled":1}`, `{"enabled":true}`, `{"enabled":true,"from":"1:00","to":"07:00","timezone":"UTC"}`, `{"enabled":true,"from":"07:00","to":"07:00","timezone":"UTC"}`, `{"enabled":true,"from":"01:00","to":"07:00","timezone":"Mars/Base"}`, `{"enabled":true,"from":"01:00","to":"07:00"}`} {
		if w := adminPost(t, a, "/api/config", `{"download":{"schedule":{"hours":`+bad+`}}}`); w.Code != 400 {
			t.Errorf("%s accepted: %d", bad, w.Code)
		}
	}
	if w := adminPost(t, a, "/api/config", `{"download":{"schedule":{"hours":{"enabled":true,"from":"23:30","to":"06:00","timezone":"Asia/Bangkok"}}}}`); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	got := a.monitor.Schedule()
	at := func(clock string) time.Time {
		when, err := time.Parse(time.RFC3339, "2026-12-27T"+clock+":00+07:00")
		if err != nil {
			t.Fatal(err)
		}
		return when.UTC()
	}
	for clock, open := range map[string]bool{"23:29": false, "23:30": true, "00:00": true, "05:59": true, "06:00": false, "12:00": false} {
		if got.Open(at(clock)) != open {
			t.Errorf("%s: open=%t", clock, !open)
		}
	}
	if w := adminPost(t, a, "/api/config", `{"download":{"schedule":{"hours":{"enabled":false}}}}`); w.Code != 200 || !a.monitor.DownloadsOpen() {
		t.Fatalf("not switched off: %d", w.Code)
	}
}
