package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"github.com/botnick/telegram-media-downloader/core-service/internal/llm"
)

func TestBotQuestion(t *testing.T) {
	for text, want := range map[string]string{
		"/ask what is it": "what is it", "/ask": "", "where is the key?": "where is the key?", "รหัสไวไฟคืออะไร?": "รหัสไวไฟคืออะไร?", "密码是什么呢朋友们？": "密码是什么呢朋友们？",
		"boat": "-", "why?": "-", "/new": "-", "/asking me?": "-", "blue boat": "-",
	} {
		got, ok := botQuestion(text)
		if !ok {
			got = "-"
		}
		if got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestBotAnswer(t *testing.T) {
	var sources []*assistantHit
	for i := range 12 {
		h := &assistantHit{Chat: "Beach"}
		h.ID, h.Date, h.SenderName = i+1, 1767225600, "Mai"
		if i == 4 {
			h.FileID = 77
		}
		sources = append(sources, h)
	}
	link := func(h *assistantHit) string { return fmt.Sprintf("https://t.me/c/1/%d", h.ID) }
	body, lines, buttons := botAnswer("It is **moonlight99** [5], before that x [2, 5][99].", sources, time.UTC, link)
	if body != "It is moonlight99 [1], before that x [2] [1]." || len(lines) != 2 || lines[0] != "[1] Beach, Mai, 2026-01-01 00:00 https://t.me/c/1/5" {
		t.Errorf("%q %q", body, lines)
	}
	if len(buttons) != 1 || buttons[0][0] != (botapi.Button{Text: "📎 1", Data: "file:77"}) {
		t.Errorf("%v", buttons)
	}
	all := ""
	for i := range 12 {
		all += fmt.Sprintf("[%d]", i+1)
	}
	if _, lines, _ := botAnswer(all, sources, time.UTC, link); len(lines) != botSourcesMost {
		t.Errorf("%d sources", len(lines))
	}
}

func TestBotAnswersAQuestion(t *testing.T) {
	a, _ := hookTestApp(t)
	assistantChat(t, a)
	bot, model := newAskBot(t), newModelFake(t)
	client := botapi.Client{Token: "1:x", Base: bot.URL, HTTP: bot.Client()}
	send := func(text string) askSent {
		t.Helper()
		if err := a.alerts.sendHits(t.Context(), client, 5, "en", 9, askedFor(text), 0); err != nil {
			t.Fatal(err)
		}
		bot.mu.Lock()
		defer bot.mu.Unlock()
		return bot.sent[len(bot.sent)-1]
	}
	if got := send("/ask what is the password"); !strings.Contains(got.text, "Settings → AI") {
		t.Errorf("%q", got.text)
	}
	if got := send("/ask"); !strings.Contains(got.text, "after /ask") {
		t.Errorf("%q", got.text)
	}
	if got := send("what is the password?"); !strings.Contains(got.text, "matches") { // looks for files, as before
		t.Errorf("%q", got.text)
	}
	key, err := a.assistant.seal(t.Context(), "good")
	if err != nil {
		t.Fatal(err)
	}
	a.assistant.mu.Lock()
	a.assistant.state.Engines = []assistantEngine{{ID: llm.Custom, URL: model.URL + "/v1", Key: key, Model: "one"}}
	a.assistant.mu.Unlock()
	model.say(func(_, system, _ string) (int, string) {
		if strings.Contains(system, "search of someone's saved") {
			return 200, `{"words":["wi-fi","password"],"from":"","to":"","chat":"","who":""}`
		}
		return 200, "moonlight99 [2]"
	})
	for _, text := range []string{"what is the password?", "/ask what is the password", "the password of the house"} { // the last finds no file
		if got := send(text); !strings.HasPrefix(got.text, "moonlight99 [1]\n\n[1] ") {
			t.Errorf("%q: %q", text, got.text)
		}
	}
	writeDownload(t, a, 1, "x/password boat.jpg", "x")
	trashExec(t, a, `UPDATE downloads SET file_name='password boat.jpg' WHERE id=1`)
	if got := send("password boat"); !strings.Contains(got.buttons, `"ask:0"`) || !strings.Contains(got.buttons, `"file:1"`) {
		t.Errorf("%q", got.buttons)
	}
	model.say(func(string, string, string) (int, string) { return 500, "" })
	if got := send("what is the password?"); !strings.Contains(got.text, "No model can answer") {
		t.Errorf("%q", got.text)
	}
}
