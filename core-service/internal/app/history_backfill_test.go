package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// #147: backfill modes, settings default, start link, failed requeue and
// the actionable processing history.

func historyTestApp(t *testing.T, requests chan telegram.HistoryRequest, transfers *atomic.Int64, ids ...int) *App {
	t.Helper()
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		if requests != nil {
			select {
			case requests <- r:
			default:
			}
		}
		visible := []int{}
		for _, id := range ids {
			if (r.OffsetID == 0 || id < r.OffsetID) && id > r.MinID {
				visible = append(visible, id)
			}
		}
		p := historyMessages(visible...)
		p.Done = true
		return p, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, transfers)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	configureDisabledHistory(t, a)
	return a
}

func setHistoryConfig(t *testing.T, a *App, history map[string]any) {
	t.Helper()
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ensureMap(cfg, "advanced")["history"] = history
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}

func historyRequest(t *testing.T, a *App, method, path, body string) (int, map[string]any) {
	t.Helper()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	rec := requestPurge(a, token, method, path, body)
	var result map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	return rec.Code, result
}

func TestHistoryDefaultModeComesFromSettings(t *testing.T) {
	var transfers atomic.Int64
	a := historyTestApp(t, nil, &transfers)
	if got := historyHTTP(t, a, "GET", "/api/history/defaults", "")["defaultMode"]; got != "pull-older" {
		t.Fatalf("default without setting=%v", got)
	}
	setHistoryConfig(t, a, map[string]any{"defaultMode": "catch-up"})
	if got := historyHTTP(t, a, "GET", "/api/history/defaults", "")["defaultMode"]; got != "catch-up" {
		t.Fatalf("defaults=%v", got)
	}
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042"}`)
	if res["mode"] != "catch-up" {
		t.Fatalf("omitted mode used %v", res["mode"])
	}
	historyFinished(t, a, res["jobId"].(string))
	res = historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","mode":"rescan"}`)
	if res["mode"] != "rescan" {
		t.Fatalf("explicit mode overridden: %v", res["mode"])
	}
	historyFinished(t, a, res["jobId"].(string))
	if code, body := historyRequest(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","mode":"sideways"}`); code != 400 {
		t.Fatalf("bad mode=%d %v", code, body)
	}
	// A legacy bare offsetId still means rescan.
	res = historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","offsetId":50}`)
	if res["mode"] != "rescan" {
		t.Fatalf("legacy offsetId mode=%v", res["mode"])
	}
	historyFinished(t, a, res["jobId"].(string))
	// The setting itself is validated when saved.
	advanced := map[string]any{"history": map[string]any{"defaultMode": "everything"}}
	sanitizeAdvancedConfig(advanced)
	if advanced["history"].(map[string]any)["defaultMode"] != "pull-older" {
		t.Fatalf("sanitized=%v", advanced["history"])
	}
	advanced = map[string]any{"history": map[string]any{"defaultMode": "rescan"}}
	sanitizeAdvancedConfig(advanced)
	if advanced["history"].(map[string]any)["defaultMode"] != "rescan" {
		t.Fatalf("sanitized valid=%v", advanced["history"])
	}
}

func TestParseHistoryStart(t *testing.T) {
	const group = "-1000000000042"
	for _, tc := range []struct {
		in   any
		id   int
		chat string
		err  string
	}{
		{nil, 0, "", ""},
		{"", 0, "", ""},
		{float64(77), 77, "", ""},
		{"77", 77, "", ""},
		{"#77", 77, "", ""},
		{"https://t.me/c/42/77", 77, "", ""},
		{"t.me/c/42/5/77", 77, "", ""},
		{"tg://privatepost?channel=42&post=77", 77, "", ""},
		{"https://t.me/somechannel/77", 77, "@somechannel", ""},
		{"https://t.me/c/43/77", 0, "", "different chat"},
		{"https://example.com/42/77", 0, "", "Start message"},
		{"0", 0, "", ""},
		{float64(0), 0, "", ""},
		{"99999999999", 0, "", "between 1"},
		{float64(1.5), 0, "", "between 1"},
		{true, 0, "", "message ID"},
	} {
		id, chat, err := parseHistoryStart(tc.in, group)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("%v: err=%v want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || id != tc.id || chat != tc.chat {
			t.Fatalf("%v: id=%d chat=%q err=%v", tc.in, id, chat, err)
		}
	}
	// The unsigned form older configs stored is the same channel.
	if _, _, err := parseHistoryStart("https://t.me/c/42/9", "42"); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryStartLinkWalksFromThatMessage(t *testing.T) {
	var transfers atomic.Int64
	requests := make(chan telegram.HistoryRequest, 4)
	a := historyTestApp(t, requests, &transfers)
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"].([]any)[0].(map[string]any)["username"] = "fixturechan"
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	// A downloaded message would normally move pull-older's start below it.
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_type,file_size,status) VALUES('-1000000000042','Old',10,'b','b','document',4,'completed')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ body, code string }{
		{`{"groupId":"-1000000000042","startLink":"https://t.me/c/77/5"}`, "START_OTHER_CHAT"},
		{`{"groupId":"-1000000000042","startLink":"https://t.me/otherchan/5"}`, "START_OTHER_CHAT"},
		{`{"groupId":"-1000000000042","startLink":"https://example.com/x/5"}`, "BAD_START"},
	} {
		code, body := historyRequest(t, a, "POST", "/api/history", tc.body)
		if code != 400 || body["code"] != tc.code {
			t.Fatalf("%s: %d %v", tc.body, code, body)
		}
	}
	for _, tc := range []struct {
		body string
		mode string
	}{
		{`{"groupId":"-1000000000042","startLink":"https://t.me/c/42/500"}`, "pull-older"},
		{`{"groupId":"-1000000000042","startFrom":"https://t.me/fixturechan/500","mode":"catch-up"}`, "catch-up"},
		{`{"groupId":"-1000000000042","offsetId":"https://t.me/c/42/500","mode":"rescan"}`, "rescan"},
		{`{"groupId":"-1000000000042","startFrom":500}`, "pull-older"},
	} {
		res := historyHTTP(t, a, "POST", "/api/history", tc.body)
		if res["mode"] != tc.mode || res["startId"] != float64(500) {
			t.Fatalf("%s: %v", tc.body, res)
		}
		j := historyFinished(t, a, res["jobId"].(string))
		if j.State != "done" {
			t.Fatalf("%s: job=%+v", tc.body, j)
		}
		r := <-requests
		if r.OffsetID != 501 {
			t.Fatalf("%s: walk started at %+v", tc.body, r)
		}
	}
}

func TestHistoryUnknownUsernameStartLinkIsCheckedByTheWorker(t *testing.T) {
	var transfers atomic.Int64
	a := historyTestApp(t, nil, &transfers)
	setHistoryConfig(t, a, map[string]any{"autoRetries": 0})
	// The fixture account resolves no usernames, so the worker cannot
	// prove the link is this chat and must stop.
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","startLink":"https://t.me/unknownchan/5"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "error" || j.Processed != 0 {
		t.Fatalf("job=%+v", j)
	}
}

func waitWorkStatus(t *testing.T, a *App, messageID int, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		a.db.Reader.QueryRow(`SELECT status FROM tgdl_work WHERE message_id=?`, messageID).Scan(&status)
		if status == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("work %d status=%s want %s", messageID, status, want)
}

func TestHistoryEveryModeRequeuesFailedDownloads(t *testing.T) {
	for _, mode := range []string{"pull-older", "catch-up"} {
		t.Run(mode, func(t *testing.T) {
			var transfers atomic.Int64
			a := historyTestApp(t, nil, &transfers, 10)
			res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042"}`)
			historyFinished(t, a, res["jobId"].(string))
			waitWorkStatus(t, a, 10, "completed")
			// A completed message is not fetched again outside a rescan,
			// even when its walk visits it.
			if _, err := a.db.Writer.Exec(`DELETE FROM downloads`); err != nil {
				t.Fatal(err)
			}
			var generation int
			a.db.Reader.QueryRow(`SELECT generation FROM tgdl_work WHERE message_id=10`).Scan(&generation)
			res = historyHTTP(t, a, "POST", "/api/history", fmt.Sprintf(`{"groupId":"-1000000000042","mode":%q}`, mode))
			if j := historyFinished(t, a, res["jobId"].(string)); j.State != "done" || j.Downloaded != 0 || j.Processed != 1 {
				t.Fatalf("completed requeued: %+v", j)
			}
			// The same message after a failed download is fetched again.
			if _, err := a.db.Writer.Exec(`UPDATE tgdl_work SET status='failed',error='network' WHERE message_id=10`); err != nil {
				t.Fatal(err)
			}
			res = historyHTTP(t, a, "POST", "/api/history", fmt.Sprintf(`{"groupId":"-1000000000042","mode":%q}`, mode))
			if j := historyFinished(t, a, res["jobId"].(string)); j.State != "done" || j.Downloaded != 1 {
				t.Fatalf("failed not requeued: %+v", j)
			}
			waitWorkStatus(t, a, 10, "completed")
			var after int
			a.db.Reader.QueryRow(`SELECT generation FROM tgdl_work WHERE message_id=10`).Scan(&after)
			if after <= generation {
				t.Fatalf("generation %d -> %d", generation, after)
			}
		})
	}
}

func TestHistoryStartRequeuesFailedRowsOutsideTheWalk(t *testing.T) {
	var transfers atomic.Int64
	a := historyTestApp(t, nil, &transfers, 10)
	if _, err := a.db.Writer.Exec(`UPDATE tgdl_queue_state SET paused=1`); err != nil {
		t.Fatal(err)
	}
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042"}`)
	historyFinished(t, a, res["jobId"].(string))
	// Paused: the row keeps its message body. Mark it failed as if every
	// attempt had run out, and make the next walk see no messages at all.
	if _, err := a.db.Writer.Exec(`UPDATE tgdl_work SET status='failed',error='network',origin='live' WHERE message_id=10`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_type,file_size,status) VALUES('-1000000000042','Old',5,'b','b','document',4,'completed')`); err != nil {
		t.Fatal(err)
	}
	// pull-older now starts below message 5, so the walk never visits 10.
	res = historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","mode":"pull-older"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.RequeuedFailed != 1 {
		t.Fatalf("job=%+v", j)
	}
	var status, origin string
	if err := a.db.Reader.QueryRow(`SELECT status,origin FROM tgdl_work WHERE message_id=10`).Scan(&status, &origin); err != nil || status != "pending" || origin != "history" {
		t.Fatalf("status=%s origin=%s %v", status, origin, err)
	}
}

func seedProcessingHistory(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_processing_attempts(group_id,group_name,message_id,file_name,outcome,reason,created_at) VALUES
		('-1000000000042','Cats',10,'tabby.jpg','downloaded','',1700000001000),
		('-1000000000042','Cats',11,'ginger.mp4','failed','network',1700000002000),
		('-1000000000043','Dogs',12,'beagle_100%.jpg','duplicate_skipped','sha256_match',1700000003000),
		('-1000000000043','Dogs',13,'poodle.jpg','interrupted','',1700000004000),
		('-1000000000043','Dogs',14,'x_y.jpg','reused','',1700000005000)`); err != nil {
		t.Fatal(err)
	}
}

func historyItems(t *testing.T, a *App, query string) ([]any, map[string]any) {
	t.Helper()
	res := historyHTTP(t, a, "GET", "/api/maintenance/processing-history?"+query, "")
	return res["items"].([]any), res
}

func TestProcessingHistoryFiltersAndSearch(t *testing.T) {
	a, _ := purgeFixture(t)
	seedProcessingHistory(t, a)
	for _, tc := range []struct {
		query string
		want  []float64
	}{
		{"", []float64{14, 13, 12, 11, 10}},
		{"outcome=failed", []float64{11}},
		{"outcome=duplicate", []float64{12}},
		{"outcome=skipped,failed", []float64{12, 11}},
		{"outcome=interrupted&groupId=-1000000000043", []float64{13}},
		{"q=GINGER", []float64{11}},
		{"q=dogs", []float64{14, 13, 12}},
		{"q=12", []float64{12}},
		{"q=%2312", []float64{12}},
		{"q=-1000000000042", []float64{11, 10}},
		{"q=%25", []float64{12}},
		{"q=_", []float64{14, 12}},
		{"since=1700000002000&until=1700000004000", []float64{12, 11}},
		{"since=1700000002&until=2023-11-15", []float64{14, 13, 12, 11}},
		{"since=1700000002500&outcome=reused", []float64{14}},
	} {
		items, res := historyItems(t, a, tc.query)
		got := []float64{}
		for _, item := range items {
			got = append(got, item.(map[string]any)["messageId"].(float64))
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.want) || res["total"] != float64(len(tc.want)) {
			t.Fatalf("%q: got %v total %v want %v", tc.query, got, res["total"], tc.want)
		}
	}
	// The outcome filter narrows rows, not the stat tiles.
	_, res := historyItems(t, a, "outcome=failed&q=cats")
	stats := res["stats"].(map[string]any)
	if stats["attempts"] != float64(2) || stats["failed"] != float64(1) || stats["downloaded"] != float64(1) {
		t.Fatalf("stats=%v", stats)
	}
	for _, query := range []string{"outcome=nope", "since=yesterday"} {
		if code, _ := historyRequest(t, a, "GET", "/api/maintenance/processing-history?"+query, ""); code != 400 {
			t.Fatalf("%s accepted: %d", query, code)
		}
	}
}

func TestProcessingHistoryRetry(t *testing.T) {
	var reads atomic.Int64
	var transfers atomic.Int64
	factory := urlFactory(func(_ context.Context, _ telegram.Dialog, id int) (*telegram.RefreshedMessage, error) {
		reads.Add(1)
		return urlMessage(id), nil
	}, func(_ context.Context, _ telegram.Attachment, w io.Writer) error {
		transfers.Add(1)
		_, err := w.Write([]byte("live"))
		return err
	})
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
	if _, err = a.db.Writer.Exec(`UPDATE tgdl_queue_state SET paused=1`); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{}`, `{"items":[{"groupId":"","messageId":1}]}`, `{"items":[{"groupId":"-1000000000042"}]}`,
		`{"items":[` + strings.Repeat(`{"groupId":"-1","messageId":1},`, 500) + `{"groupId":"-1","messageId":2}]}`} {
		if code, _ := historyRequest(t, a, "POST", "/api/maintenance/processing-history/retry", body); code != 400 {
			t.Fatalf("%.60s accepted: %d", body, code)
		}
	}
	// No queue row: read the message again from Telegram and queue it.
	res := historyHTTP(t, a, "POST", "/api/maintenance/processing-history/retry", `{"items":[{"groupId":"-1000000000042","messageId":10},{"groupId":"-1000000000042","messageId":"10"},{"groupId":"-1000000000042","messageId":12}]}`)
	results := res["results"].([]any)
	if res["queued"] != float64(1) || len(results) != 2 || reads.Load() != 2 {
		t.Fatalf("telegram retry=%v reads=%d", res, reads.Load())
	}
	first, second := results[0].(map[string]any), results[1].(map[string]any)
	if first["ok"] != true || first["via"] != "telegram" || second["ok"] != false || !strings.Contains(fmt.Sprint(second["error"]), "no downloadable media") {
		t.Fatalf("results=%v", results)
	}
	// A failed queue row with its message is requeued without Telegram.
	if _, err = a.db.Writer.Exec(`UPDATE tgdl_work SET status='failed',error='network' WHERE message_id=10`); err != nil {
		t.Fatal(err)
	}
	res = historyHTTP(t, a, "POST", "/api/maintenance/processing-history/retry", `{"items":[{"groupId":"-1000000000042","messageId":10}]}`)
	if res["queued"] != float64(1) || res["results"].([]any)[0].(map[string]any)["via"] != "queue" || reads.Load() != 2 {
		t.Fatalf("queue retry=%v reads=%d", res, reads.Load())
	}
	waitWorkStatusOnly(t, a, 10, "pending")
	// Story keys cannot be read back as message links.
	res = historyHTTP(t, a, "POST", "/api/maintenance/processing-history/retry", `{"items":[{"groupId":"-1000000000042","messageId":4294967396}]}`)
	if res["queued"] != float64(0) || res["results"].([]any)[0].(map[string]any)["error"] == nil {
		t.Fatalf("story retry=%v", res)
	}
}

func waitWorkStatusOnly(t *testing.T, a *App, messageID int, want string) {
	t.Helper()
	var status string
	if err := a.db.Reader.QueryRow(`SELECT status FROM tgdl_work WHERE message_id=?`, messageID).Scan(&status); err != nil || status != want {
		t.Fatalf("work %d status=%s %v want %s", messageID, status, err, want)
	}
}
