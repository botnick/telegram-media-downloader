package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

const archiveChannel = int64(555)
const archiveGroup = "-1000000000555"

func archiveMsg(id int, date int, text string) *tg.Message {
	return &tg.Message{ID: id, Date: date, Message: text, PeerID: &tg.PeerChannel{ChannelID: archiveChannel}, FromID: &tg.PeerUser{UserID: 7}}
}

func archiveTestApp(t *testing.T, enabled bool) (*App, string) {
	t.Helper()
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	cfg, _ := a.config.Load(context.Background())
	cfg["groups"] = []any{map[string]any{"id": archiveGroup, "name": "Archive chat", "archiveMessages": enabled}, map[string]any{"id": "-1000000000999", "name": "Other"}}
	if err := a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, token
}

func archiveGet(t *testing.T, a *App, token, path string) (int, string) {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestMessageArchiveStoresEditsDeletesAndServes(t *testing.T) {
	a, token := archiveTestApp(t, true)
	ctx := context.Background()
	names := newArchiveNames([]tg.UserClass{&tg.User{ID: 7, FirstName: "Somchai", LastName: "J"}}, nil)

	first := archiveMsg(1, 1000, "สวัสดีครับ ทดสอบการค้นหา")
	first.Entities = []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 6}}
	reply := archiveMsg(2, 1001, "a reply")
	reply.ReplyTo = &tg.MessageReplyHeader{ReplyToMsgID: 1}
	fwd := archiveMsg(3, 1002, "")
	fwd.FwdFrom = tg.MessageFwdHeader{FromName: "Hidden Sender", Date: 900}
	fwd.Flags.Set(2) // fwd_from present
	svc := &tg.MessageService{ID: 4, Date: 1003, PeerID: &tg.PeerChannel{ChannelID: archiveChannel}, Action: &tg.MessageActionPinMessage{}}
	other := &tg.Message{ID: 9, Date: 1000, Message: "not archived", PeerID: &tg.PeerChannel{ChannelID: 999}}
	if n := a.archiveMessages(ctx, "acct1", []tg.MessageClass{first, reply, fwd, svc, other}, names); n != 4 {
		t.Fatalf("stored %d, want 4 (only the archived chat)", n)
	}
	// An edit replaces the text and keeps the sender name it does not carry.
	edited := archiveMsg(2, 1001, "an edited reply")
	edited.EditDate = 1100
	edited.Flags.Set(15)
	a.archiveMessages(ctx, "acct1", []tg.MessageClass{edited}, newArchiveNames(nil, nil))
	// Telegram deletes message 1: it stays, marked.
	if err := a.observeRescueUpdate(ctx, "acct1", &tg.UpdateDeleteChannelMessages{ChannelID: archiveChannel, Messages: []int{1}}); err != nil {
		t.Fatal(err)
	}

	code, body := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages")
	if code != 200 {
		t.Fatalf("messages=%d %s", code, body)
	}
	var out struct {
		Messages []archivedView `json:"messages"`
		Total    int            `json:"total"`
		Deleted  int            `json:"deleted"`
		Enabled  bool           `json:"enabled"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 4 || out.Deleted != 1 || !out.Enabled || len(out.Messages) != 4 {
		t.Fatalf("summary %+v", out)
	}
	m := out.Messages
	if m[0].ID != 1 || !m[0].Deleted || m[0].SenderName != "Somchai J" || !strings.Contains(string(m[0].Entities), `"bold"`) {
		t.Fatalf("first %+v", m[0])
	}
	if m[1].Text != "an edited reply" || m[1].EditDate != 1100 || m[1].SenderName != "Somchai J" || m[1].Reply == nil || !strings.HasPrefix(m[1].Reply.Text, "สวัสดี") {
		t.Fatalf("edited reply %+v reply=%+v", m[1], m[1].Reply)
	}
	if !strings.Contains(string(m[2].Forward), "Hidden Sender") {
		t.Fatalf("forward %+v", m[2])
	}
	if !strings.Contains(string(m[3].Service), `"pin"`) {
		t.Fatalf("service %+v", m[3])
	}

	// Search: Thai through the trigram index, and a short query.
	for q, want := range map[string]int{"ค้นหา": 1, "edited": 1, "zz": 0, "Somchai": 3} {
		_, body := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages?q="+urlPathEscape(q))
		var res struct {
			Messages []archivedView `json:"messages"`
		}
		_ = json.Unmarshal([]byte(body), &res)
		if len(res.Messages) != want {
			t.Fatalf("search %q: %d results, want %d (%s)", q, len(res.Messages), want, body)
		}
	}
	// Paging: newest page first, then older.
	_, body = archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages?limit=2")
	var page struct {
		Messages []archivedView `json:"messages"`
		HasOlder bool           `json:"hasOlder"`
	}
	_ = json.Unmarshal([]byte(body), &page)
	if len(page.Messages) != 2 || page.Messages[0].ID != 3 || !page.HasOlder {
		t.Fatalf("newest page %s", body)
	}
	_, body = archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages?limit=2&before=3")
	page.Messages, page.HasOlder = nil, false
	_ = json.Unmarshal([]byte(body), &page)
	if len(page.Messages) != 2 || page.Messages[0].ID != 1 || page.HasOlder {
		t.Fatalf("older page %s", body)
	}

	// Exports.
	code, body = archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages/export?format=json")
	var exported struct {
		Chat     map[string]any `json:"chat"`
		Messages []archivedView `json:"messages"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &exported) != nil || len(exported.Messages) != 4 || exported.Chat["name"] != "Archive chat" {
		t.Fatalf("json export %d %s", code, body)
	}
	code, body = archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages/export?format=html")
	if code != 200 || !strings.Contains(body, "an edited reply") || !strings.Contains(body, "deleted on Telegram") || strings.Contains(body, "<script") {
		t.Fatalf("html export %d %s", code, body)
	}
}

func TestMessageArchiveOffByDefaultAndPageHook(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	ctx := context.Background()
	if n := a.archiveMessages(ctx, "acct1", []tg.MessageClass{archiveMsg(1, 1, "x")}, newArchiveNames(nil, nil)); n != 0 {
		t.Fatal("archived a chat with archiveMessages off")
	}
	a2, _ := archiveTestApp(t, true)
	a2.archiveHistoryPage(ctx, "acct1", telegram.HistoryPage{Messages: []tg.MessageClass{archiveMsg(5, 5, "text only")},
		Entities: &tg.Updates{Users: []tg.UserClass{&tg.User{ID: 7, Username: "som"}}}})
	var name string
	if err := a2.db.Reader.QueryRow(`SELECT sender_name FROM tgdl_chat_messages WHERE message_id=5`).Scan(&name); err != nil || name != "@som" {
		t.Fatalf("history page %q %v", name, err)
	}
}

func TestMessageArchiveHTMLEscapes(t *testing.T) {
	v := archivedView{ID: 1, Date: 1, SenderName: "<b>x</b>", Text: `<script>alert(1)</script>`}
	if out := archivedHTML(v); strings.Contains(out, "<script>") || strings.Contains(out, "<b>x") {
		t.Fatalf("unescaped: %s", out)
	}
}

func TestMessageArchiveLinksDownloadedMedia(t *testing.T) {
	a, token := archiveTestApp(t, true)
	ctx := context.Background()
	m := archiveMsg(5, 2000, "with photo")
	m.Media = &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1}}
	a.archiveMessages(ctx, "acct1", []tg.MessageClass{m, archiveMsg(6, 2001, "legacy"), archiveMsg(7, 2002, "gone")}, newArchiveNames(nil, nil))
	for _, q := range []string{
		`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_type,file_size,status) VALUES('` + archiveGroup + `','Archive chat',5,'a.jpg','Archive chat/images/a.jpg','photo',10,'completed')`,
		`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_type,file_size,status) VALUES('` + archiveGroup + `','Archive chat',6,'b.mp4','b.mp4','video',20,'completed')`,
		`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_type,file_size,status) VALUES('` + archiveGroup + `','Archive chat',7,'c.jpg',NULL,'photo',30,'completed')`,
	} {
		if _, err := a.db.Writer.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_, body := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages")
	var out struct {
		Messages []archivedView `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Messages) != 3 {
		t.Fatalf("%v %s", err, body)
	}
	got := map[int]archivedMedia{}
	for _, v := range out.Messages {
		if len(v.Media) != 1 {
			t.Fatalf("message %d media %+v", v.ID, v.Media)
		}
		got[v.ID] = v.Media[0]
	}
	if g := got[5]; g.FullPath != "Archive chat/images/a.jpg" || g.Type != "images" || g.Storage != "" {
		t.Fatalf("relative path %+v", g)
	}
	if g := got[6]; !strings.HasSuffix(g.FullPath, "/videos/b.mp4") || g.Type != "videos" {
		t.Fatalf("legacy filename-only path %+v", g)
	}
	if g := got[7]; g.Storage != "missing" {
		t.Fatalf("removed file %+v", g)
	}
}

func TestEditedMessagesKeepTheirTexts(t *testing.T) {
	a, token := archiveTestApp(t, true)
	ctx := context.Background()
	store := func(id, edited int, text string) {
		m := archiveMsg(id, 1000+id, text)
		if edited > 0 {
			m.EditDate = edited
			m.Flags.Set(15)
		}
		a.archiveMessages(ctx, "acct1", []tg.MessageClass{m}, newArchiveNames(nil, nil))
	}
	store(1, 0, "price is 100 baht")
	store(2, 0, "never edited")
	store(1, 2000, "price is 200 baht")
	store(1, 2000, "price is 200 baht") // the same edit again
	store(1, 0, "price is 100 baht")    // a history page from before the edit
	store(1, 3000, "sold")
	store(3, 0, "")
	store(3, 2500, "a caption came later")

	texts := func(id int) string {
		_, body := archiveGet(t, a, token, fmt.Sprintf("/api/chats/%s/messages/%d/edits", archiveGroup, id))
		return body
	}
	if got := strings.TrimSpace(texts(1)); got != `{"texts":[{"date":1001,"replacedAt":2000,"text":"price is 100 baht"},{"date":2000,"replacedAt":3000,"text":"price is 200 baht"},{"date":3000,"replacedAt":0,"text":"sold"}]}` {
		t.Error(got)
	}
	if got := texts(3); strings.Count(got, `"text"`) != 1 {
		t.Error("an empty text was kept", got)
	}
	if code, _ := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages/99/edits"); code != 404 {
		t.Error(code)
	}
	_, list := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages")
	if strings.Count(list, `"edits":2`) != 1 || strings.Count(list, `"edits"`) != 1 {
		t.Error(list)
	}
	for format, want := range map[string]string{"json": `"earlier":[{"date":1001`, "html": "Earlier texts (2)"} {
		if _, body := archiveGet(t, a, token, "/api/chats/"+archiveGroup+"/messages/export?format="+format); !strings.Contains(body, want) {
			t.Error(format, body)
		}
	}

	// The search lists changes, newest change first, and finds words that are gone.
	store(5, 0, "first")
	store(5, 2100, "second")
	a.markArchivedDeleted(ctx, "acct1", archiveChannel, []int{2})
	search := func(query string) (ids []int, body string) {
		code, body := archiveGet(t, a, token, "/api/messages/search?"+query)
		var got struct {
			Messages []foundMessage
			Next     string
			Total    int
		}
		if err := json.Unmarshal([]byte(body), &got); code != 200 || err != nil {
			t.Fatal(code, body)
		}
		for _, m := range got.Messages {
			ids = append(ids, m.ID)
		}
		return ids, body
	}
	if ids, body := search("show=edited"); !slices.Equal(ids, []int{1, 5}) || !strings.Contains(body, `"earlier":"price is 200 baht"`) || !strings.Contains(body, `"changedAt":3000`) || !strings.Contains(body, `"total":2`) {
		t.Error(ids, body)
	}
	if ids, body := search("show=edited&limit=1"); !slices.Equal(ids, []int{1}) || !strings.Contains(body, `"next":"3000_`) {
		t.Error(ids, body)
	} else {
		next := body[strings.Index(body, `"next":"`)+8:]
		if ids, _ := search("show=edited&limit=1&before=" + next[:strings.Index(next, `"`)]); !slices.Equal(ids, []int{5}) {
			t.Error("second page", ids)
		}
	}
	if ids, _ := search("show=edited&q=100+baht"); !slices.Equal(ids, []int{1}) {
		t.Error("a word that was edited away", ids)
	}
	if ids, _ := search("show=deleted"); !slices.Equal(ids, []int{2}) {
		t.Error("deleted", ids)
	}
	for _, bad := range []string{"", "show=else", "show=edited&q=a"} {
		if code, _ := archiveGet(t, a, token, "/api/messages/search?"+bad); code != 400 {
			t.Errorf("%q = %d", bad, code)
		}
	}

	// A bot that edits all day keeps the original and the latest 49.
	for i := range 80 {
		store(1, 4000+i, fmt.Sprintf("price %d", i))
	}
	got := texts(1)
	if strings.Count(got, `"text"`) != 51 || !strings.Contains(got, "100 baht") || !strings.Contains(got, `"price 78"`) || strings.Contains(got, `"price 20"`) {
		t.Error(got)
	}
	if _, err := a.db.Writer.Exec(`DELETE FROM tgdl_chat_messages`); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = a.db.Reader.QueryRow(`SELECT COUNT(*) FROM tgdl_message_edits`).Scan(&left)
	if left != 0 {
		t.Errorf("%d texts outlive their message", left)
	}
}
