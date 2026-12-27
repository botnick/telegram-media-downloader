package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// askBot is a Bot API that keeps what was sent, files included.
type askBot struct {
	mu      sync.Mutex
	updates []string
	sent    []askSent
	notes   []string
	refuse  func(askSent) string
	*httptest.Server
}

type askSent struct{ method, text, buttons, name, file string }

func newAskBot(t *testing.T) *askBot {
	bot := &askBot{}
	bot.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		got := askSent{method: method}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
			}
			got.text, got.buttons = r.FormValue("caption"), r.FormValue("reply_markup")
			for _, files := range r.MultipartForm.File {
				f, _ := files[0].Open()
				raw, _ := io.ReadAll(f)
				got.name, got.file = files[0].Filename, string(raw)
			}
		} else {
			var body map[string]json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.Unmarshal(body["text"], &got.text)
			got.buttons = string(body["reply_markup"])
		}
		bot.mu.Lock()
		defer bot.mu.Unlock()
		switch method {
		case "getUpdates":
			fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(bot.updates, ","))
			bot.updates = nil
			return
		case "answerCallbackQuery":
			bot.notes = append(bot.notes, got.text)
		case "sendChatAction", "setMyCommands":
		default:
			if bot.refuse != nil {
				if why := bot.refuse(got); why != "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":%q}`, why)
					return
				}
			}
			bot.sent = append(bot.sent, got)
		}
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":1}}`)
	}))
	t.Cleanup(bot.Close)
	return bot
}

func TestAskTheBot(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	write := func(name string, content []byte) {
		t.Helper()
		path := filepath.Join(a.downloadsDir, "Boats", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id int, name, kind, caption, created string, size int) {
		t.Helper()
		if _, err := a.db.Writer.Exec(`INSERT INTO downloads(id,group_id,group_name,message_id,file_name,file_path,file_size,file_type,caption,created_at,posted_at) VALUES(?,?,?,?,?,?,?,?,?,datetime('now',?),1767225600)`,
			id, "-1000000000042", "Boats", id, name, "Boats/"+name, size, kind, caption, created); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 11; i++ {
		name := fmt.Sprintf("harbour_%02d.jpg", i)
		write(name, []byte("picture"))
		add(i, name, "photo", "", "-3 days", 7)
	}
	add(20, "huge.mp4", "video", "the whole trip", "-3 days", 60_000_000)
	write("huge.mp4", nil)
	if err := os.Truncate(filepath.Join(a.downloadsDir, "Boats", "huge.mp4"), 60_000_000); err != nil {
		t.Fatal(err)
	}
	add(21, "lost.pdf", "document", "", "-3 days", 5)
	write("notes.pdf", []byte("pages"))
	add(22, "notes.pdf", "document", "read this", "-1 hours", 5)
	// One thumbnail is there, so the answer comes with a sheet.
	thumb := thumbCachePath(filepath.Join(a.dataDir, "thumbs"), 11)
	if err := os.MkdirAll(filepath.Dir(thumb), 0o700); err != nil {
		t.Fatal(err)
	}
	var small bytes.Buffer
	if err := jpeg.Encode(&small, image.NewGray(image.Rect(0, 0, 64, 40)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, small.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	bot := newAskBot(t)
	s := newAlertService(a)
	s.base = bot.URL
	sealed, err := s.sealToken(ctx, testBotToken)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.state.Token, s.state.ChatID, s.state.Address = sealed, 500, "https://media.example.com"
	s.setSaveLocked(true)
	s.state.SaveSince = 50
	s.mu.Unlock()
	next := int64(1)
	ask := func(update string) []askSent {
		t.Helper()
		bot.mu.Lock()
		bot.sent, bot.notes = nil, nil
		bot.updates = []string{fmt.Sprintf(`{"update_id":%d,%s}`, next, update)}
		bot.mu.Unlock()
		var err error
		if next, err = s.pollSaves(ctx, ctx, next); err != nil {
			t.Fatal(err)
		}
		s.answers.Wait()
		bot.mu.Lock()
		defer bot.mu.Unlock()
		return bot.sent
	}
	const chat = `"chat":{"id":500,"type":"private"}`
	word := func(text string) []askSent {
		return ask(`"message":{"message_id":9,"date":5000,` + chat + `,"text":"` + text + `"}`)
	}
	press := func(from int, data, question string) []askSent {
		return ask(fmt.Sprintf(`"callback_query":{"id":"7","from":{"id":%d},"data":%q,"message":{"message_id":10,%s%s}}`, from, data, chat, question))
	}
	one := func(got []askSent) askSent {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%d answers: %.300v", len(got), got)
		}
		return got[0]
	}

	got := one(word("harbour"))
	if got.method != "sendPhoto" || !strings.HasPrefix(got.text, "🔎 “harbour”: 11 file(s)\n\n1. harbour_11.jpg · Boats · ") || strings.Count(got.text, "\n") != 10 {
		t.Fatalf("%s %q", got.method, got.text)
	}
	if picture, err := jpeg.Decode(strings.NewReader(got.file)); err != nil || picture.Bounds().Dx() != 3*sheetCell+2*sheetGap {
		t.Fatal("sheet", err)
	}
	if !strings.Contains(got.buttons, `"file:11"`) || !strings.Contains(got.buttons, `"text":"More (10–11)","callback_data":"more:9"`) {
		t.Fatal(got.buttons)
	}
	got = one(press(500, "more:9", `,"reply_to_message":{"message_id":9,"text":"harbour"}`))
	if got.method != "sendMessage" || !strings.Contains(got.text, "\n10. harbour_02.jpg") || strings.Contains(got.buttons, "more:") {
		t.Fatalf("%+v", got)
	}
	if sent := press(500, "more:9", ""); len(sent) != 0 || bot.notes[0] != alertText("en", "ask_again") {
		t.Fatal(sent, bot.notes)
	}
	if got = one(word("/new")); !strings.HasPrefix(got.text, "🆕 Last 24 hours: 1 file(s)\n\n1. read this · Boats") {
		t.Fatal(got.text)
	}
	if got = one(word("submarine")); got.text != "Nothing in your library matches “submarine”." {
		t.Fatal(got.text)
	}
	if got = one(word("/start")); got.text != alertText("en", "save_help") {
		t.Fatal(got.text)
	}

	got = one(press(500, "file:3", ""))
	if got.method != "sendPhoto" || got.file != "picture" || got.name != "harbour_03.jpg" || !strings.Contains(got.buttons, `"https://media.example.com/#/file/3"`) || !strings.Contains(got.buttons, "https://t.me/c/42/3") {
		t.Fatalf("%+v", got)
	}
	if got = one(press(500, "file:22", "")); got.method != "sendDocument" || got.text != "read this" || got.file != "pages" {
		t.Fatalf("%+v", got)
	}
	if got = one(press(500, "file:20", "")); got.method != "sendMessage" || !strings.Contains(got.text, "too large") || !strings.Contains(got.buttons, "/#/file/20") {
		t.Fatalf("%+v", got)
	}
	if got = one(press(500, "file:21", "")); !strings.Contains(got.text, "cannot be read") {
		t.Fatal(got.text)
	}
	if got = one(press(500, "file:999", "")); got.text != alertText("en", "ask_gone") {
		t.Fatal(got.text)
	}
	// Somebody else, and buttons that are not ours.
	if sent := press(501, "file:3", ""); len(sent) != 0 || len(bot.notes) != 0 {
		t.Fatal("a stranger got an answer", sent, bot.notes)
	}
	if sent := press(500, "file:-1", ""); len(sent) != 0 || len(bot.notes) != 1 {
		t.Fatal(sent, bot.notes)
	}

	// Telegram refuses the address first and then the picture itself.
	bot.refuse = func(m askSent) string {
		switch {
		case strings.Contains(m.buttons, "media.example.com"):
			return "Bad Request: inline keyboard button URL 'x' is invalid: Wrong HTTP URL"
		case m.method == "sendPhoto":
			return "Bad Request: PHOTO_INVALID_DIMENSIONS"
		}
		return ""
	}
	if got = one(press(500, "file:3", "")); got.method != "sendDocument" || got.file != "picture" || strings.Contains(got.buttons, "example.com") || !strings.Contains(got.buttons, "t.me") {
		t.Fatalf("%+v", got)
	}
	if got = one(word("harbour")); got.method != "sendMessage" || !strings.Contains(got.buttons, "file:11") {
		t.Fatalf("%+v", got)
	}
}

func TestAskedFor(t *testing.T) {
	for text, want := range map[string]string{" red   boat ": "red boat", "/new": "/new", "/start abc": "", "": "", strings.Repeat("a", 201): ""} {
		if got := askedFor(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
	q := askQuery("#Sea red # boat")
	if len(q.tags) != 1 || q.tags[0] != "Sea" || q.search != "red # boat" {
		t.Fatalf("%+v", q)
	}
	if got := truncateUnits("a😀b", 3); got != "a😀…" {
		t.Fatal(got)
	}
}
