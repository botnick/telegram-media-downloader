package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/llm"
)

func TestTranslatesOnceAndInOneGo(t *testing.T) {
	a, token := hookTestApp(t)
	assistantChat(t, a)
	f := newModelFake(t)
	const path = "/api/assistant/translate"
	if e := assistantEvents(t, a, token, path, `{"chat":"-1001","ids":[1],"lang":"Thai"}`); e[len(e)-1]["code"] != "NO_MODEL" {
		t.Fatalf("%v", e)
	}
	if rec := assistantRequest(a, token, http.MethodPut, "/api/assistant/services/custom", `{"url":"`+f.URL+`","key":"good","model":"one"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	for _, bad := range []string{`{"chat":"-1001","ids":[],"lang":"Thai"}`, `{"ids":[1],"lang":"Thai"}`, `{"chat":"-1001","ids":[1],"lang":"<x>"}`} {
		if rec := assistantRequest(a, token, http.MethodPost, path, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	first := len(f.texts)
	f.say(func(_, _, text string) (int, string) {
		if strings.HasPrefix(text, "[[1]] thanks") { // the one that was left out
			return 200, "ขอบคุณ"
		}
		return 200, "[[1]] ไวไฟ\nบ้าน [[3]] = [[4]] โอเค [[99]] ?"
	})
	ones := func(events []map[string]any) map[float64]any {
		out := map[float64]any{}
		for _, e := range events {
			if e["type"] == "one" {
				if out[e["id"].(float64)] = e["text"]; e["same"] == true {
					out[e["id"].(float64)] = "="
				}
			}
		}
		return out
	}
	const ask = `{"chat":"-1001","ids":[1,2,3,4,5,77],"lang":"Thai"}`
	for range 2 {
		events := assistantEvents(t, a, token, path, ask)
		got := ones(events)
		if got[1] != "ไวไฟ\nบ้าน" || got[2] != "ขอบคุณ" || got[3] != "=" || got[4] != "=" || got[5] != "โอเค" || len(got) != 6 || events[len(events)-1]["type"] != "done" {
			t.Fatalf("%v", events)
		}
	}
	if asked := f.texts[first:]; len(asked) != 2 || strings.Contains(asked[0], "moonlight99") {
		t.Errorf("%q", asked)
	}
	trashExec(t, a, `UPDATE tgdl_chat_messages SET text='see you' WHERE message_id=5`)
	f.say(func(string, string, string) (int, string) { return 200, "[[1]] แล้วเจอกัน" })
	if got := ones(assistantEvents(t, a, token, path, ask)); got[5] != "แล้วเจอกัน" {
		t.Errorf("an edited message keeps its old translation: %v", got)
	}
	trashExec(t, a, `DELETE FROM tgdl_chat_messages WHERE message_id<6`)
	if n := trashText(t, a, `SELECT COUNT(*) FROM tgdl_translations`); n != "0" {
		t.Errorf("%s translations outlive their messages", n)
	}
	f.say(func(string, string, string) (int, string) { return 429, "" })
	if e := assistantEvents(t, a, token, path, `{"chat":"-1001","ids":[6],"lang":"Thai"}`); e[len(e)-1]["code"] != "BUSY" {
		t.Errorf("%v", e)
	}
}

// An answer that broke off is not kept as if it were whole, and what is gone
// is answered as well.
func TestTranslationThatBrokeOff(t *testing.T) {
	a, token := hookTestApp(t)
	assistantChat(t, a)
	asked := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		answer, end := `[[1]] รับกล่องเย็น`, "stop"
		if asked == 1 {
			answer, end = `[[1]] ขอบคุณ\n[[2]] รับกล่อ`, "length"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"%s"},"finish_reason":"%s"}]}`, answer, end)
	}))
	defer server.Close()
	a.assistant.mu.Lock()
	a.assistant.state = assistantState{Engines: []assistantEngine{{ID: llm.Custom, URL: server.URL, Models: []string{"m"}}}}
	a.assistant.mu.Unlock()
	texts := map[float64]any{}
	for _, e := range assistantEvents(t, a, token, "/api/assistant/translate", `{"chat":"-1001","ids":[2,3,99],"lang":"Thai"}`) {
		if e["type"] == "one" {
			texts[e["id"].(float64)] = e["text"]
			if e["failed"] == true {
				texts[e["id"].(float64)] = false
			}
		}
	}
	if texts[2] != "ขอบคุณ" || texts[3] != "รับกล่องเย็น" || texts[99] != false || asked != 2 {
		t.Errorf("%v, asked %d", texts, asked)
	}
}

func TestNumberedAnswers(t *testing.T) {
	answer := "Sure:\n[[1]] one [x] two\n[[2]] = [[3]] [[ three"
	for _, step := range []int{1, 2, 3, 7, len(answer)} {
		got := map[int]string{}
		n := numbered{heard: func(number int, piece string) { got[number] += piece }}
		for piece := range slices.Chunk([]byte(answer), step) {
			n.hear(string(piece))
		}
		if strings.TrimSpace(got[1]) != "one [x] two" || got[2] != "" || !strings.HasPrefix("[[ three", got[3]) {
			t.Errorf("%d: %v", step, got)
		}
	}
	if got := readNumbered(answer); got[1] != "one [x] two" || got[2] != "=" || got[3] != "[[ three" || len(got) != 3 {
		t.Errorf("%v", got)
	}
}

func TestNeedsTranslation(t *testing.T) {
	for _, c := range []struct {
		text, language string
		want           bool
	}{
		{"👍 https://example.com/page @someone #tag 123", "German", false},
		{"ใครมี link zoom บ้าง", "Thai", false},
		{"see you at บ้านทะเล tomorrow", "Thai", true},
		{"hello", "English", true}, // the model says that it is
		{"明日会いましょう", "Japanese", false},
		{"明天见", "Japanese", true},
		{"明天见", "Simplified Chinese", false},
		{"明天见", "Chinese (China)", false},
		{"明日会いましょう", "Chinese", true},
		{"안녕하세요", "Korean", false},
	} {
		if got := needsTranslation(c.text, c.language); got != c.want {
			t.Errorf("%q into %s: %v", c.text, c.language, got)
		}
	}
}
