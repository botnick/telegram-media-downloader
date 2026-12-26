package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

type searchAnswer struct {
	Messages []foundMessage `json:"messages"`
	Chats    []foundChat    `json:"chats"`
	Total    int64          `json:"total"`
	Next     string         `json:"next"`
	Archived *bool          `json:"archived"`
	Terms    []string       `json:"terms"`
}

func searchFor(t *testing.T, a *App, token string, params url.Values) searchAnswer {
	t.Helper()
	code, body := archiveGet(t, a, token, "/api/messages/search?"+params.Encode())
	if code != 200 {
		t.Fatalf("%v = %d %s", params, code, body)
	}
	var out searchAnswer
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func foundIDs(answer searchAnswer) string {
	var ids []string
	for _, m := range answer.Messages {
		ids = append(ids, fmt.Sprintf("%s/%d", m.GroupID, m.ID))
	}
	return strings.Join(ids, " ")
}

func TestMessageSearchAcrossChats(t *testing.T) {
	a, token := archiveTestApp(t, true)
	ctx := context.Background()
	if out := searchFor(t, a, token, url.Values{"q": {"invoice"}}); out.Archived == nil || *out.Archived || len(out.Messages) != 0 {
		t.Fatalf("empty archive = %+v", out)
	}
	add := func(group string, id int, date int64, sender, text string, extra ...any) {
		t.Helper()
		var service, deleted, kind any
		if len(extra) == 3 {
			service, deleted, kind = extra[0], extra[1], extra[2]
		}
		if _, err := a.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_id,sender_name,text,service,deleted_at,media_kind,archived_at) VALUES(?,?,?,'7',?,?,?,?,?,1)`, group, id, date, sender, text, service, deleted, kind); err != nil {
			t.Fatal(err)
		}
	}
	add("-1", 10, 100, "Alex", "The invoice for March")
	add("-1", 11, 300, "Mai", "ใบแจ้งหนี้ของเดือนมีนาคม invoice")
	add("-2", 10, 200, "Invoice Bot", "paid 100%", nil, 5, "photo")
	add("-2", 12, 200, "Alex", "march of the penguins")
	add("-2", 13, 250, "Invoice Bot", "", `{"a":"join"}`, nil, nil)
	add("-3", 1, 400, "Lin", "发票 已付")
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_type,file_path) VALUES('-2',10,'a.jpg','photo','x/a.jpg'),('-1',10,'a.pdf','document','x/a.pdf')`); err != nil {
		t.Fatal(err)
	}

	out := searchFor(t, a, token, url.Values{"q": {"invoice"}})
	if foundIDs(out) != "-1/11 -2/10 -1/10" || out.Total != 3 || !reflect.DeepEqual(out.Chats, []foundChat{{"-1", 2}, {"-2", 1}}) || out.Archived != nil {
		t.Fatalf("invoice = %s %+v", foundIDs(out), out)
	}
	if m := out.Messages[1]; !m.Deleted || m.MediaKind != "photo" || m.FileID == 0 || m.FileType != "images" || out.Messages[2].FileID != 0 {
		t.Fatalf("details = %+v", out.Messages)
	}
	for q, want := range map[string]string{
		"march INVOICE":   "-1/10",       // any order, any case
		`"invoice march"`: "",            // not as a phrase
		`"for March"`:     "-1/10",       //
		"alex march":      "-2/12 -1/10", // a sender and a word
		"แจ้งหนี้":        "-1/11",       //
		"发票":              "-3/1",        // two characters
		"发票 已付":           "-3/1",        //
		"0%":              "-2/10",       // not a wildcard
		"in_":             "",            //
		`inv" OR "x`:      "-1/10",       // three words (invoice, for, Alex), no query syntax
		"nothing at all":  "",
	} {
		if got := foundIDs(searchFor(t, a, token, url.Values{"q": {q}})); got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
	if out := searchFor(t, a, token, url.Values{"q": {"invoice"}, "chat": {"-2"}}); foundIDs(out) != "-2/10" || out.Total != 3 {
		t.Errorf("one chat = %+v", out)
	}
	if out := searchFor(t, a, token, url.Values{"q": {"invoice"}, "from": {"200"}, "to": {"300"}}); foundIDs(out) != "-2/10" || out.Total != 1 {
		t.Errorf("dates = %+v", out)
	}
	for _, bad := range []string{"", "q=", "q=a", "q=a+b", "q=%22%22", "q=" + strings.Repeat("a", 1001), "q=abc&from=x", "q=abc&before=x", "q=abc&before=1_x"} {
		if code, _ := archiveGet(t, a, token, "/api/messages/search?"+bad); code != 400 {
			t.Errorf("%s = %d", bad, code)
		}
	}

	guest, err := a.sessions.Create(ctx, "guest")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := archiveGet(t, a, guest, "/api/messages/search?q=invoice"); code != 403 {
		t.Errorf("guest = %d", code)
	}
	rr := httptest.NewRecorder()
	a.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/messages/search?q=invoice", nil))
	if rr.Code != 401 {
		t.Errorf("signed out = %d", rr.Code)
	}
}

func TestMessageSearchPages(t *testing.T) {
	a, token := archiveTestApp(t, true)
	for i := range 25 {
		// Many messages share a second, in different chats.
		if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,text,archived_at) VALUES(?,?,?,'same words',1)`, fmt.Sprint(-1-i%3), i, 100+i/10); err != nil {
			t.Fatal(err)
		}
	}
	seen, before := map[string]bool{}, ""
	for page := range 4 {
		params := url.Values{"q": {"words"}, "limit": {"10"}}
		if before != "" {
			params.Set("before", before)
		}
		out := searchFor(t, a, token, params)
		if (page == 0) != (len(out.Chats) == 3) {
			t.Fatalf("page %d chats = %v", page, out.Chats)
		}
		for _, m := range out.Messages {
			key := fmt.Sprint(m.GroupID, "/", m.ID)
			if seen[key] {
				t.Fatalf("%s twice", key)
			}
			seen[key] = true
		}
		if before = out.Next; before == "" {
			break
		}
	}
	if len(seen) != 25 || before != "" {
		t.Fatalf("seen %d, next %q", len(seen), before)
	}
}

func TestSearchSnippet(t *testing.T) {
	long := strings.Repeat("ก่อน ", 100) + "ที่นี่ NEEDLE นะ " + strings.Repeat("หลัง ", 100)
	got := searchSnippet(long, []string{"needle"})
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !strings.Contains(got, "NEEDLE") || len([]rune(got)) > searchSnippetRunes+6 {
		t.Fatalf("snippet = %q", got)
	}
	if got := searchSnippet("a\n\n b", nil); got != "a b" {
		t.Fatalf("short = %q", got)
	}
	if got := searchSnippet(strings.Repeat("x", 500), []string{"alex"}); !strings.HasPrefix(got, "xxx") || !strings.HasSuffix(got, "x…") {
		t.Fatalf("sender match = %q", got)
	}
}
