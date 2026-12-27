package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func unsentMessage(id int, peer tg.PeerClass, text string) *tg.Message {
	return &tg.Message{ID: id, PeerID: peer, Message: text, Date: int(time.Now().Unix())}
}

func unsentTexts(t *testing.T, a *App) string {
	t.Helper()
	return strings.ReplaceAll(trashText(t, a, `SELECT text FROM tgdl_unsent WHERE deleted_at IS NOT NULL ORDER BY id`), "\n", "|")
}

func TestUnsentKeepsOnlyWhatWasTakenBack(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	ann, family, channel := &tg.PeerUser{UserID: 777}, &tg.PeerChat{ChatID: 55}, &tg.PeerChannel{ChannelID: 42}
	from := &tg.Updates{Users: []tg.UserClass{&tg.User{ID: 777, FirstName: "Ann"}}, Chats: []tg.ChatClass{&tg.Chat{ID: 55, Title: "Family"}, &tg.Channel{ID: 42, Title: "News", Broadcast: true}}}
	send := func(account string, m *tg.Message, u tg.UpdatesClass) {
		t.Helper()
		m.SetFlags()
		a.archiveLiveMessage(ctx, account, m, u)
	}
	remove := func(account string, u tg.UpdateClass) {
		t.Helper()
		if err := a.observeRescueUpdate(ctx, account, u); err != nil {
			t.Fatal(err)
		}
	}
	send("main", unsentMessage(1, ann, "before it was on"), from)
	remove("main", &tg.UpdateDeleteMessages{Messages: []int{1}})
	if got := unsentTexts(t, a); got != "" {
		t.Fatalf("off by default, but kept %q", got)
	}
	set := watchCall(t, a, token, "PUT", "/api/unsent/settings", `{"enabled":true}`, 200)["settings"].(map[string]any)
	if set["hours"] != 48.0 || set["private"] != true || set["channels"] != false {
		t.Fatal(set)
	}
	watchCall(t, a, token, "PUT", "/api/unsent/settings", `{"hours":0}`, 400)

	send("main", unsentMessage(2, ann, "I miss you"), from)
	send("main", unsentMessage(3, ann, "stays"), &tg.UpdateShort{}) // no names this time
	mine := unsentMessage(4, ann, "mine")
	mine.Out = true
	send("main", mine, from)
	timed := unsentMessage(5, ann, "with a timer")
	timed.TTLPeriod = 60
	send("main", timed, from)
	once := unsentMessage(6, ann, "")
	once.Media = &tg.MessageMediaPhoto{TTLSeconds: 10, Photo: &tg.Photo{ID: 1}}
	send("main", once, from)
	send("main", unsentMessage(7, channel, "from a channel"), from)
	in := unsentMessage(8, family, "in the family")
	in.FromID = ann
	send("main", in, from)
	send("second", unsentMessage(2, &tg.PeerUser{UserID: 9}, "same number, other account"), from)
	old := unsentMessage(9, ann, "edited after a week")
	old.Date -= 7 * 24 * 3600
	send("main", old, from)
	send("main", unsentMessage(2, ann, "never mind"), from) // edited
	remove("main", &tg.UpdateDeleteMessages{Messages: []int{2, 4, 5, 6, 8, 9}})
	remove("main", &tg.UpdateDeleteChannelMessages{ChannelID: 42, Messages: []int{7}})
	if got := unsentTexts(t, a); got != "never mind|in the family" {
		t.Fatal(got)
	}
	list := watchCall(t, a, token, "GET", "/api/unsent", "", 200)
	items := list["items"].([]any)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if list["total"] != 2.0 || first["sender"] != "Ann" || first["chat"] != "Family" || first["kind"] != "groups" || second["before"] != "I miss you" || second["chat"] != "Ann" {
		t.Fatal(list)
	}
	if found := watchCall(t, a, token, "GET", "/api/unsent?chat=-55", "", 200); found["total"] != 1.0 {
		t.Fatal(found)
	}
	if found := watchCall(t, a, token, "GET", "/api/unsent?q=miss+ann", "", 200); found["total"] != 1.0 {
		t.Fatal(found)
	}

	// Nobody took it back within the time: forgotten. What was taken back stays.
	if err := a.unsent.sweep(ctx, time.Now().Add(47*time.Hour)); err != nil {
		t.Fatal(err)
	}
	count := func() string { return trashText(t, a, `SELECT COUNT(*)||'/'||COUNT(deleted_at) FROM tgdl_unsent`) }
	if got := count(); got != "4/2" {
		t.Fatal(got)
	}
	if err := a.unsent.sweep(ctx, time.Now().Add(49*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != "2/2" {
		t.Fatal(got)
	}
	watchCall(t, a, token, "DELETE", "/api/unsent", fmt.Sprintf(`{"ids":[%v]}`, first["id"]), 200)
	watchCall(t, a, token, "DELETE", "/api/unsent", `{"all":true}`, 200)
	if got := count(); got != "0/0" {
		t.Fatal(got)
	}
}

func TestUnsentKeepsSmallFiles(t *testing.T) {
	old := unsentPatience
	unsentPatience = 0
	defer func() { unsentPatience = old }()
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		return &historyTestAccount{recoveryTestAccount: recoveryTestAccount{id: c.ID, fixtureAccount: fixtureAccount{handle: handler, download: func(_ context.Context, m telegram.Attachment, w io.Writer) error {
			_, err := fmt.Fprintf(w, "file %d", m.MessageID)
			return err
		}}}}, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	ctx := context.Background()
	if err := a.startMonitor(ctx); err != nil {
		t.Fatal(err)
	}
	token, err := a.sessions.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	watchCall(t, a, token, "PUT", "/api/unsent/settings", `{"enabled":true}`, 200)
	for id, size := range map[int]int64{1: 6, 2: 6, 3: unsentFileMax + 1} {
		m := ruleMessage(id, 0, "", "voice.html", "audio/ogg", size, 0)
		m.PeerID, m.Date = &tg.PeerUser{UserID: 777}, int(time.Now().Unix())
		m.SetFlags()
		a.archiveLiveMessage(ctx, "one", m, &tg.Updates{})
	}
	files := func() int {
		list, _ := os.ReadDir(filepath.Join(a.dataDir, "unsent"))
		return len(list)
	}
	eventually(t, "both files are kept", func() bool { return trashText(t, a, `SELECT COUNT(file) FROM tgdl_unsent`) == "2" })
	if err := a.observeRescueUpdate(ctx, "one", &tg.UpdateDeleteMessages{Messages: []int{1, 3}}); err != nil {
		t.Fatal(err)
	}
	if err := a.unsent.sweep(ctx, time.Now().Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := files(); n != 1 {
		t.Fatalf("%d files left, want the one that was taken back", n)
	}
	items := watchCall(t, a, token, "GET", "/api/unsent", "", 200)["items"].([]any)
	state := map[float64]string{}
	var id float64
	for _, raw := range items {
		item := raw.(map[string]any)
		state[item["messageId"].(float64)] = item["media"].(map[string]any)["file"].(string)
		if item["messageId"] == 1.0 {
			id = item["id"].(float64)
		}
	}
	if state[1] != "here" || state[3] != "missing" {
		t.Fatal(state)
	}
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/unsent/%d/file", int(id)), nil)
	r.AddCookie(&http.Cookie{Name: "tg_dl_session", Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "file 1" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	watchCall(t, a, token, "DELETE", "/api/unsent", `{"all":true}`, 200)
	if n := files(); n != 0 {
		t.Fatalf("%d files left after deleting all", n)
	}
}

func TestUnsentIsTold(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	watchCall(t, a, token, "PUT", "/api/unsent/settings", `{"enabled":true}`, 200)
	s := a.alerts
	s.mu.Lock()
	s.state.Token, s.state.ChatID, s.state.Lang = "x", 5, "th"
	s.state.Events["unsent"] = true
	s.mu.Unlock()
	if err := s.checkUnsent(ctx); err != nil { // from now on
		t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
	users := &tg.Updates{Users: []tg.UserClass{&tg.User{ID: 777, FirstName: "Ann"}}}
	for i := 1; i <= 12; i++ {
		a.archiveLiveMessage(ctx, "main", unsentMessage(i, &tg.PeerUser{UserID: 777}, fmt.Sprintf("words %d", i)), users)
	}
	a.unsent.deleted(ctx, "main", 0, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	for range 2 { // once only
		if err := s.checkUnsent(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.state.Outbox) != 1 || !strings.Contains(s.state.Outbox[0].Text, "🗑 Ann\nwords 1\n") || !strings.Contains(s.state.Outbox[0].Text, "อีก 2 ข้อความ") {
		t.Fatalf("%+v", s.state.Outbox)
	}
}
