package app

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func timelineApp(t *testing.T) (*App, string) {
	t.Helper()
	a, token := archiveTestApp(t, true)
	for id, posted := range map[int]string{
		1: "2021-12-27T17:30:00Z", // the 28th in Bangkok
		2: "2021-12-28T10:00:00Z",
		3: "2021-12-28T17:30:00Z", // the 29th
		4: "2023-12-28T03:00:00Z",
		5: "2023-03-31T18:00:00Z", // April in Bangkok
		6: "2026-12-28T03:00:00Z", // this year
		7: "2022-12-28T03:00:00Z", // flagged
		8: "2020-02-29T03:00:00Z",
	} {
		writeDownload(t, a, id, fmt.Sprintf("x/v%d.jpg", id), "x")
		at, err := time.Parse(time.RFC3339, posted)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type='photo',posted_at=? WHERE id=?`, at.Unix(), id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET nsfw_score=0.95 WHERE id=7; UPDATE downloads SET reactions=9 WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	return a, token
}

func TestTimelineCountsMonthsWhereTheReaderIs(t *testing.T) {
	a, token := timelineApp(t)
	months := func(query string) string {
		t.Helper()
		out := []string{}
		for _, m := range watchCall(t, a, token, "GET", "/api/timeline?"+query, "", 200)["months"].([]any) {
			m := m.(map[string]any)
			out = append(out, fmt.Sprint(m["month"], "=", m["count"]))
		}
		return strings.Join(out, " ")
	}
	if got := months("zone=Asia/Bangkok"); got != "2026-12=1 2023-12=1 2023-04=1 2022-12=1 2021-12=3 2020-02=1" {
		t.Fatal(got)
	}
	if got := months(""); !strings.Contains(got, "2023-03=1") {
		t.Fatal(got)
	}
	if got := months("groupId=-100&type=images&include=peers"); !strings.Contains(got, "2021-12=3") {
		t.Fatal(got)
	}
	if got := months("type=videos") + months("groupId=-5") + months("q=nothing"); got != "" {
		t.Fatal(got)
	}
	if got := months("q=v5"); got != "2023-03=1" {
		t.Fatal(got)
	}
	watchCall(t, a, token, "GET", "/api/timeline?zone=Mars/Base", "", 400)
	watchCall(t, a, token, "GET", "/api/timeline?album=99", "", 404)

	// Choosing a month lists by post date, in every feed, with peers too.
	from, to := time.Date(2021, 12, 1, 0, 0, 0, 0, time.UTC).Unix(), time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for _, path := range []string{"/api/downloads/all?", "/api/downloads/-100?", "/api/downloads/all?include=peers&", "/api/downloads/search?q=.jpg&"} {
		out := watchCall(t, a, token, "GET", fmt.Sprintf("%sfrom=%d&to=%d", path, from, to), "", 200)
		if got := watchIDs(out); got != "[3 2 1]" || out["total"] != 3.0 {
			t.Fatal(path, got, out["total"])
		}
	}
	if got := watchIDs(watchCall(t, a, token, "GET", fmt.Sprintf("/api/downloads/all?to=%d&sort=posted_asc", from), "", 200)); got != "[8]" {
		t.Fatal(got)
	}
}

func TestOnThisDay(t *testing.T) {
	a, token := timelineApp(t)
	at := time.Date(2021, 12, 28, 5, 0, 0, 0, time.UTC).Unix()
	for i, text := range []string{"ok", strings.Repeat("a long story ", 10), "see you tomorrow", "good night all", "caption"} {
		kind := any(nil)
		if text == "caption" {
			kind = "photo"
		}
		if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_name,text,media_kind,archived_at) VALUES(?,?,?,'Ann',?,?,1)`, archiveGroup, i+1, at+int64(i), text, kind); err != nil {
			t.Fatal(err)
		}
	}
	years := func(token, query string) string {
		t.Helper()
		out := []string{}
		for _, y := range watchCall(t, a, token, "GET", "/api/on-this-day?zone="+url.QueryEscape("Asia/Bangkok")+"&"+query, "", 200)["years"].([]any) {
			y := y.(map[string]any)
			said := []any{}
			for _, m := range y["messages"].([]any) {
				said = append(said, m.(map[string]any)["messageId"])
			}
			out = append(out, fmt.Sprintf("%v%v%v%v%v", y["year"], watchIDs(y), y["total"], said, y["written"]))
		}
		return strings.Join(out, " ")
	}
	// Best liked first; the flagged one of 2022 and this year's stay away.
	if got := years(token, "day=2026-12-28"); got != "2023[4]1[]0 2021[2 1]2[2 3 4]4" {
		t.Fatal(got)
	}
	if got := years(token, "day=2026-02-28"); got != "" {
		t.Fatal(got)
	}
	if got := years(token, "day=2024-02-29"); got != "2020[8]1[]0" {
		t.Fatal(got)
	}
	guest, err := a.sessions.Create(t.Context(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	if got := years(guest, "day=2026-12-28"); got != "2023[4]1[]0 2021[2 1]2[]0" {
		t.Fatal("guest", got)
	}
	watchCall(t, a, guest, "PUT", "/api/on-this-day/settings", `{"library":false}`, 403)
	watchCall(t, a, token, "GET", "/api/on-this-day?day=tomorrow", "", 400)

	day := time.Date(2026, 12, 28, 9, 0, 0, 0, time.FixedZone("", 7*3600))
	if files, n, err := a.memoriesCount(t.Context(), day); err != nil || files != 3 || n != 2 {
		t.Fatal(files, n, err)
	}
	if out := watchCall(t, a, token, "GET", "/api/on-this-day/settings", "", 200); out["library"] != true {
		t.Fatal(out)
	}
	watchCall(t, a, token, "PUT", "/api/on-this-day/settings", `{"without":["-100","`+archiveGroup+`","-100"]}`, 200)
	a.memories.settings = nil // read again, as after a restart
	if out := watchCall(t, a, token, "GET", "/api/on-this-day/settings", "", 200); out["library"] != true || len(out["without"].([]any)) != 2 {
		t.Fatal(out)
	}
	if got := years(token, "day=2026-12-28"); got != "" {
		t.Fatal(got)
	}
	if files, _, err := a.memoriesCount(t.Context(), day); err != nil || files != 0 {
		t.Fatal(files, err)
	}
}
