package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func TestSaveRequests(t *testing.T) {
	var messages []botapi.Message
	if err := json.Unmarshal([]byte(`[
		{"message_id":1,"date":100,"photo":[{}],"media_group_id":"7","forward_origin":{"type":"channel","chat":{"id":-1000000000042},"message_id":11}},
		{"message_id":2,"date":100,"video":{},"media_group_id":"7","forward_origin":{"type":"channel","chat":{"id":-1000000000042},"message_id":12}},
		{"message_id":3,"date":101,"document":{},"forward_origin":{"type":"hidden_user"}},
		{"message_id":4,"date":102,"text":"look: https://t.me/some_chat/15, and (t.me/c/42/9?single) https://t.me/some_chat/15"},
		{"message_id":5,"date":103,"text":"this one","entities":[{"url":"https://t.me/other/3/8"},{"url":"https://example.com/1"}]},
		{"message_id":6,"date":104,"text":"hello"},
		{"message_id":7,"date":105,"text":"https://t.me/some_chat"},
		{"message_id":8,"date":106,"text":"/help"},
		{"message_id":9,"date":106,"text":"a long post","forward_origin":{"type":"channel"}}
	]`), &messages); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range saveRequests(messages) {
		got = append(got, fmt.Sprintf("%d %s %v %v %v%v%v%s", r.replyTo, r.chat, r.ids, r.dates, r.single, r.help, r.bad, r.ask))
	}
	want := []string{
		"1 -1000000000042 [11 12] [100 100] falsefalsefalse",
		"3  [] [101] falsefalsefalse",
		"4 @some_chat [15] [] falsefalsefalse",
		"4 -1000000000042 [9] [] truefalsefalse",
		"5 @other [8] [] falsefalsefalse",
		"6  [] [] falsefalsefalsehello",
		"7  [0] [] falsefalsetrue",
		"8  [] [] falsetruefalse",
		"9  [] [] falsetruefalse",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// saveTestAccount reads the channel of viewTestAccount, whose messages 10 and
// 11 are an album, and its own chat with the bot.
type saveTestAccount struct{ viewTestAccount }

func (a *saveTestAccount) ResolveDialog(_ context.Context, query string) (telegram.Dialog, error) {
	switch query {
	case "-1000000000042", "@photos":
		return telegram.Dialog{ID: "-1000000000042", Name: "Photos", Username: "photos", Type: "channel"}, nil
	case "@my_alerts_bot":
		return telegram.Dialog{ID: "123456789", Name: "Alerts", Type: "bot"}, nil
	}
	return telegram.Dialog{}, errors.New("no such chat here")
}

func (a *saveTestAccount) sent(id int) *tg.Message {
	m := a.message(id)
	m.PeerID, m.Out, m.Date = &tg.PeerUser{UserID: 123456789}, true, 5000+id
	return m
}

func (a *saveTestAccount) HistoryPage(context.Context, telegram.Dialog, telegram.HistoryRequest) (telegram.HistoryPage, error) {
	return telegram.HistoryPage{Messages: []tg.MessageClass{a.sent(2), a.sent(1)}, Done: true}, nil
}

func (a *saveTestAccount) ReadMessageBatch(ctx context.Context, d telegram.Dialog, ids []int) ([]*telegram.RefreshedMessage, error) {
	if d.ID != "123456789" {
		out, err := a.viewTestAccount.ReadMessageBatch(ctx, d, ids)
		for _, m := range out {
			if m.Message.ID == 10 || m.Message.ID == 11 {
				m.Message.SetGroupedID(77)
			}
		}
		return out, err
	}
	var out []*telegram.RefreshedMessage
	for _, id := range ids {
		out = append(out, &telegram.RefreshedMessage{Message: a.sent(id), Entities: &tg.Updates{}, Dialog: &d})
	}
	return out, nil
}

func (a *saveTestAccount) DownloadMedia(_ context.Context, _ telegram.Attachment, w io.Writer) error {
	_, err := w.Write([]byte("live"))
	return err
}

// chatBot is a Bot API with a conversation: what the owner sends, what the
// bot answered, and how the answers were edited.
type chatBot struct {
	mu      sync.Mutex
	updates []string
	asked   []int64
	answers []string
	*httptest.Server
}

func newChatBot(t *testing.T) *chatBot {
	bot := &chatBot{}
	bot.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bot.mu.Lock()
		defer bot.mu.Unlock()
		var body struct {
			Offset  int64  `json:"offset"`
			Text    string `json:"text"`
			Message int    `json:"message_id"`
			Reply   struct {
				To int `json:"message_id"`
			} `json:"reply_parameters"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] {
		case "getUpdates":
			bot.asked = append(bot.asked, body.Offset)
			fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(bot.updates, ","))
			bot.updates = nil
		case "sendMessage":
			bot.answers = append(bot.answers, body.Text)
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, len(bot.answers))
		case "editMessageText":
			bot.answers[body.Message-1] = body.Text
			fmt.Fprint(w, `{"ok":true,"result":{}}`)
		}
	}))
	t.Cleanup(bot.Close)
	return bot
}

func TestSentToTheBotIsDownloaded(t *testing.T) {
	account := &saveTestAccount{}
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account.recoveryTestAccount = recoveryTestAccount{id: c.ID, fixtureAccount: fixtureAccount{handle: handler}}
		account.read = func(context.Context, telegram.Dialog, int) (*telegram.RefreshedMessage, error) {
			return nil, errors.New("not used")
		}
		return account, nil
	}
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
	bot := newChatBot(t)
	s := newAlertService(a)
	s.base, s.saveCheck = bot.URL, 10*time.Millisecond
	sealed, err := s.sealToken(context.Background(), testBotToken)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.state.Token, s.state.BotUsername, s.state.ChatID = sealed, "my_alerts_bot", 500
	s.setSaveLocked(true)
	s.state.SaveSince = 50
	s.mu.Unlock()

	next := int64(0)
	send := func(want string, updates ...string) {
		t.Helper()
		bot.mu.Lock()
		bot.answers = nil
		for i, u := range updates {
			bot.updates = append(bot.updates, fmt.Sprintf(`{"update_id":%d,"message":%s}`, next+int64(i), u))
		}
		bot.mu.Unlock()
		var err error
		if next, err = s.pollSaves(context.Background(), context.Background(), next); err != nil {
			t.Fatal(err)
		}
		var got string
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			bot.mu.Lock()
			got = strings.Join(bot.answers, " | ")
			bot.mu.Unlock()
			if got == want {
				return
			}
		}
		t.Fatalf("answers %q, want %q", got, want)
	}
	const mine = `"chat":{"id":500,"type":"private"},`
	// One picture of an album stands for all of it.
	send("✅ Saved 2 file(s) from “Photos” (8 B).", `{"message_id":1,"date":5000,`+mine+`"text":"https://t.me/photos/10"}`)
	send("✅ Already in your library: 2 file(s) from “Photos”.", `{"message_id":2,"date":5000,`+mine+`"photo":[{}],"forward_origin":{"type":"channel","chat":{"id":-1000000000042},"message_id":11}}`)
	send("✅ Saved 1 file(s) from “Photos” (4 B).", `{"message_id":3,"date":5000,`+mine+`"text":"t.me/c/42/12?single"}`)
	// From a chat no account reads, and from nowhere: the copy sent to the bot.
	send("✅ Saved 1 file(s) from “Alerts” (4 B).", `{"message_id":4,"date":5001,`+mine+`"photo":[{}],"forward_origin":{"type":"channel","chat":{"id":-1000000000099},"message_id":11}}`)
	send("✅ Saved 1 file(s) from “Alerts” (4 B).", `{"message_id":5,"date":5002,`+mine+`"video":{}}`)
	send(alertText("en", "save_no_copy"), `{"message_id":6,"date":6000,`+mine+`"video":{}}`)
	send(alertText("en", "save_gone"), `{"message_id":7,"date":6000,`+mine+`"text":"https://t.me/photos/900"}`)
	send(alertText("en", "save_unreadable"), `{"message_id":8,"date":6000,`+mine+`"text":"https://t.me/secret_place/1"}`)
	send(alertText("en", "save_help"), `{"message_id":9,"date":6000,`+mine+`"text":"/help"}`)
	// Strangers and what was sent before saving was on get no answer.
	send("", `{"message_id":10,"date":6000,"chat":{"id":501},"text":"https://t.me/photos/1"}`, `{"message_id":11,"date":10,`+mine+`"text":"https://t.me/photos/1"}`)
	if next != 11 || bot.asked[0] != 0 || bot.asked[len(bot.asked)-1] != 9 {
		t.Fatal("offsets", next, bot.asked)
	}
	var rows int
	if err := a.db.Reader.QueryRow(`SELECT COUNT(*) FROM downloads`).Scan(&rows); err != nil || rows != 5 {
		t.Fatal("downloads", rows, err)
	}
}

func TestSavingFollowsTheSettings(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	if !h.s.state.Save {
		t.Fatal("saving is off after connecting")
	}
	if _, view := h.call(h.s.handleSave, `{"save":false}`); view["save"] != false || view["canSave"] != true {
		t.Fatal(view)
	}
	// Stored settings from before saving existed leave it off.
	if _, view := h.call(h.s.handleSave, `{"save":true}`); view["save"] != true {
		t.Fatal(view)
	}
	h.s.mu.Lock()
	h.s.state.ChatID = -100
	h.s.setSaveLocked(true)
	on := h.s.state.Save
	h.s.mu.Unlock()
	if on {
		t.Fatal("a group may send files")
	}
}

func TestSaveWaitEndsWhenSettingsChange(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.s.now = time.Now
	h.bot.mu.Lock()
	h.bot.updates = `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`
	h.bot.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.runSaves(ctx); close(done) }()
	problem := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			h.s.mu.Lock()
			got := h.s.state.SaveError
			h.s.mu.Unlock()
			if strings.Contains(got, want) && (want != "" || got == "") {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("problem %q, want %q", got, want)
			}
		}
	}
	problem("Conflict")
	h.call(h.s.handleSave, `{"save":false}`)
	problem("")
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
}
