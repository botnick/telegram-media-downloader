package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestYearCountsWhereTheReaderIs(t *testing.T) {
	a, token := timelineApp(t)
	for id, posted := range map[int]string{
		20: "2022-12-31T18:00:00Z", // 2023 in Bangkok
		21: "2023-12-31T16:59:59Z", // the last second of 2023 there
		22: "2023-12-31T17:00:00Z", // the first of 2024
		23: "2023-12-28T05:00:00Z",
	} {
		writeDownload(t, a, id, fmt.Sprintf("x/v%d.bin", id), "four")
		at, _ := time.Parse(time.RFC3339, posted)
		if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_type='sticker',file_size=4,posted_at=? WHERE id=?`, at.Unix(), id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET file_size=10 WHERE id<20; UPDATE downloads SET reactions=5 WHERE id IN (4,7);
		INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_name,text,archived_at) VALUES('-100',1,?,'Ann','hello',1)`, time.Date(2023, 5, 1, 0, 0, 0, 0, time.UTC).Unix()); err != nil {
		t.Fatal(err)
	}
	call := func(token, query string) map[string]any {
		t.Helper()
		return watchCall(t, a, token, "GET", "/api/year?zone=Asia/Bangkok&"+query, "", 200)
	}
	y := call(token, "year=2023")
	if y["files"] != 5.0 || y["size"] != 32.0 || y["written"] != 1.0 {
		t.Fatal(y["files"], y["size"], y["written"])
	}
	months := ""
	for i, m := range y["months"].([]any) {
		m := m.(map[string]any)
		if m["files"] != 0.0 {
			months += fmt.Sprint(i+1, "=", m["files"], " ")
		}
		// What the page says is what the library shows when it is opened.
		from, to := int64(m["from"].(float64)), int64(m["to"].(float64))
		if got := watchCall(t, a, token, "GET", fmt.Sprintf("/api/downloads/all?from=%d&to=%d", from, to), "", 200)["total"]; got != m["files"] {
			t.Errorf("month %d: %v here, %v in the library", i+1, m["files"], got)
		}
	}
	if months != "1=1 4=1 12=3 " {
		t.Fatal(months)
	}
	kinds := fmt.Sprint(y["kinds"])
	if !strings.Contains(kinds, "files:2 size:20 type:images") || !strings.Contains(kinds, "files:3 size:12 type:other") {
		t.Fatal(kinds)
	}
	busiest := y["busiest"].(map[string]any)
	if busiest["files"] != 2.0 || int64(busiest["from"].(float64)) != time.Date(2023, 12, 27, 17, 0, 0, 0, time.UTC).Unix() {
		t.Fatal(busiest)
	}
	if liked := y["liked"].([]any); len(liked) != 1 || liked[0].(map[string]any)["id"] != 4.0 {
		t.Fatal(liked)
	}
	// The flagged one of 2022 counts, but does not come up.
	if y := call(token, "year=2022"); y["files"] != 1.0 || len(y["liked"].([]any)) != 0 {
		t.Fatal(y)
	}
	if y := call(token, "year=2019"); y["files"] != 0.0 || y["busiest"] != nil || len(y["chats"].([]any)) != 0 {
		t.Fatal(y)
	}
	// Without a year: the latest that is over.
	if y := call(token, ""); int(y["year"].(float64)) >= time.Now().Year() {
		t.Fatal(y["year"])
	}
	guest, err := a.sessions.Create(t.Context(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	if y := call(guest, "year=2023"); y["files"] != 5.0 || y["written"] != nil {
		t.Fatal("guest", y)
	}
	watchCall(t, a, token, "PUT", "/api/on-this-day/settings", `{"without":["-100"]}`, 200)
	if y := call(token, "year=2023"); y["files"] != 5.0 || len(y["chats"].([]any)) != 0 || len(y["liked"].([]any)) != 0 || y["written"] != 0.0 {
		t.Fatal(y)
	}
	for _, query := range []string{"year=1999", "year=x", fmt.Sprint("year=", time.Now().Year()+2), "zone=Mars/Base"} {
		watchCall(t, a, token, "GET", "/api/year?"+query, "", 400)
	}
}

func TestYearWithSummerTime(t *testing.T) {
	a, token := timelineApp(t)
	at := time.Date(2023, 6, 30, 22, 30, 0, 0, time.UTC) // July in Berlin, June without its summer time
	writeDownload(t, a, 30, "x/v30.jpg", "x")
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET posted_at=? WHERE id=30`, at.Unix()); err != nil {
		t.Fatal(err)
	}
	y := watchCall(t, a, token, "GET", "/api/year?year=2023&zone=Europe/Berlin", "", 200)
	if got := y["months"].([]any)[6].(map[string]any)["files"]; got != 1.0 {
		t.Fatal(y["months"])
	}
}
