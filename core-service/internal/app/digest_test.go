package app

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"github.com/botnick/telegram-media-downloader/core-service/internal/llm"
)

func TestBotSumsUpChosenChats(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.bot.take()
	model := newModelFake(t)
	key, err := h.a.assistant.seal(t.Context(), "good")
	if err != nil {
		t.Fatal(err)
	}
	h.a.assistant.mu.Lock()
	h.a.assistant.state.Engines = []assistantEngine{{ID: llm.Custom, URL: model.URL + "/v1", Key: key, Model: "one"}}
	h.a.assistant.mu.Unlock()
	model.say(func(_, system, text string) (int, string) {
		if !strings.Contains(system, "Write in Thai") {
			t.Errorf("%s", system)
		}
		return 200, fmt.Sprintf("- %d lines [1]", strings.Count(text[:max(0, strings.LastIndex(text, "\n\n("))], "\n"))
	})
	n := 0
	say := func(chat string, count int) {
		for range count {
			n++
			trashExec(t, h.a, `INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_name,text,archived_at) VALUES(?,?,?,'Mai','hello',1)`, chat, n, h.clock.Unix())
		}
	}
	at := func(day, hour, minute int) { h.clock = time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	run := func(want ...string) {
		t.Helper()
		if err := h.s.sendDigests(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := h.bot.take()
		if len(got) != len(want) {
			t.Fatalf("%q", got)
		}
		for i := range want {
			if !strings.Contains(got[i], want[i]) {
				t.Errorf("%q is missing in %q", want[i], got[i])
			}
		}
	}
	if _, out := h.call(h.s.handleGet, ``); out["digests"] == nil { // the page expects a list
		t.Error("no list")
	}
	at(26, 8, 0)
	say("-1009", 3) // before the summary time that has passed
	at(26, 12, 0)
	h.call(h.s.handleSave, `{"dailyTime":"09:00","timezone":"UTC","lang":"th"}`)
	if code, _ := h.call(h.s.handleSave, `{"digests":{"":true}}`); code != http.StatusBadRequest {
		t.Error(code)
	}
	_, out := h.call(h.s.handleSave, `{"digests":{"-1009":true,"-1008":true}}`)
	if list := out["digests"].([]any); len(list) != 2 {
		t.Fatalf("%v", out)
	}
	say("-1009", 6)
	say("-1008", 2)
	run() // tomorrow
	at(27, 8, 59)
	run()
	at(27, 9, 0)
	run("6 ข้อความ\n\n• 6 lines")
	run()
	say("-1008", 3) // now there are enough, but not today
	run()
	at(28, 9, 0)
	run("-1008")
	say("-1009", 7)
	at(29, 16, 0) // off for more than six hours
	run()
	at(30, 9, 0)
	model.say(func(string, string, string) (int, string) { return 500, "" })
	if err := h.s.sendDigests(t.Context()); err == nil {
		t.Error("a summary that failed is not tried again")
	}
	h.a.assistant.mu.Lock()
	h.a.assistant.clearLocked(llm.Custom)
	h.a.assistant.mu.Unlock()
	model.say(func(string, string, string) (int, string) { return 200, "- fine" })
	run("• fine")
	if note := h.s.quiet(t.Context(), "-1009", "en"); !strings.Contains(note, "No more") {
		t.Error(note)
	}
	if _, out := h.call(h.s.handleGet, ``); !slices.Equal(out["digests"].([]any), []any{"-1008"}) || out["digestChats"] == nil {
		t.Errorf("%v", out)
	}
}

func TestDigestText(t *testing.T) {
	var sources []*assistantHit
	for i := range 3 {
		h := &assistantHit{}
		h.ID = i + 1
		sources = append(sources, h)
	}
	link := func(h *assistantHit) string {
		if h.ID == 3 {
			return ""
		}
		return fmt.Sprint("https://t.me/c/1/", h.ID)
	}
	text, entities := digestText("📰 A", "- **B** 😀 [2][1].\n\n- C [3, 9]", sources, link)
	if text != "📰 A\n\n• B 😀 [1] [2].\n\n• C" {
		t.Errorf("%q", text)
	}
	want := []botapi.Entity{{Type: "bold", Length: 4}, {Type: "text_link", Offset: 13, Length: 3, URL: "https://t.me/c/1/2"}, {Type: "text_link", Offset: 17, Length: 3, URL: "https://t.me/c/1/1"}}
	if !slices.Equal(entities, want) {
		t.Errorf("%v", entities)
	}
	if text, entities := digestText("A", strings.Repeat("- "+strings.Repeat("x", 80)+" [1]\n", 100), sources, link); len([]rune(text)) > digestLength || len(entities) < 20 {
		t.Errorf("%d %d", len(text), len(entities))
	}
}
