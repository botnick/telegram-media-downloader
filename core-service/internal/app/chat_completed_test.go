package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

const completedChat = "-1000000000042"

func completedTestApp(t *testing.T, page func(context.Context, telegram.HistoryRequest) (telegram.HistoryPage, error)) (*App, string) {
	t.Helper()
	var transfers atomic.Int64
	if page == nil {
		page = func(context.Context, telegram.HistoryRequest) (telegram.HistoryPage, error) {
			return telegram.HistoryPage{Done: true}, nil
		}
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, token
}

func decodeRecorder(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out
}

func savedGroup(t *testing.T, a *App) map[string]any {
	t.Helper()
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	group := configuredGroupByID(cfg, completedChat)
	if group == nil {
		t.Fatal("test chat missing from config")
	}
	return group
}

func TestCompletedChatBlocksEveryDownloadUntilTurnedOff(t *testing.T) {
	a, token := completedTestApp(t, nil)
	if rec := requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"enabled":true}`); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	rec := requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":true}`)
	if rec.Code != 200 {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body.String())
	}
	group := savedGroup(t, a)
	if group["completed"] != true || group["enabled"] != false || number(group["completedAt"], 0) <= 0 {
		t.Fatalf("completed group = %v", group)
	}
	// Monitoring cannot be switched back on while the chat is completed.
	if rec = requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"enabled":true}`); rec.Code != 409 || decodeRecorder(t, rec.Body.Bytes())["code"] != chatCompletedCode {
		t.Fatalf("enable while completed: %d %s", rec.Code, rec.Body.String())
	}
	// A whole-config save from an older tab does not switch it back on either.
	if rec = requestPurge(a, token, "POST", "/api/config", `{"groups":[{"id":"`+completedChat+`","enabled":true}]}`); rec.Code != 200 {
		t.Fatalf("config save: %d %s", rec.Code, rec.Body.String())
	}
	if group = savedGroup(t, a); group["enabled"] != false || group["completed"] != true {
		t.Fatalf("after config save = %v", group)
	}
	// No backfill.
	if rec = requestPurge(a, token, "POST", "/api/history", `{"groupId":"`+completedChat+`","limit":5}`); rec.Code != 409 || decodeRecorder(t, rec.Body.Bytes())["code"] != chatCompletedCode {
		t.Fatalf("backfill while completed: %d %s", rec.Code, rec.Body.String())
	}
	// No retry from the processing history.
	rec = requestPurge(a, token, "POST", "/api/maintenance/processing-history/retry", `{"items":[{"groupId":"`+completedChat+`","messageId":7}]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), chatCompletedCode) {
		t.Fatalf("retry while completed: %d %s", rec.Code, rec.Body.String())
	}
	// The filter refuses every origin, including links and backfill.
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	message := updateFixture().Updates[0].(*tg.UpdateNewChannelMessage).Message.(*tg.Message)
	for _, origin := range []string{"live", "history", "url", "stories"} {
		if _, allowed, err := a.monitorFilterConfig(engine.WithOrigin(context.Background(), origin), cfg, "one", message, nil); err != nil || allowed {
			t.Fatalf("filter origin %s: allowed=%v err=%v", origin, allowed, err)
		}
	}
	// Work queued earlier is refused when it comes up.
	work := &engine.Work{GroupID: completedChat, AccountID: "one", Origin: "history"}
	if err := a.ingestWork(context.Background(), work, message, nil); !errors.Is(err, engine.ErrFiltered) {
		t.Fatalf("queued work for a completed chat: %v", err)
	}

	// Turning it off restores everything.
	if rec = requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":false}`); rec.Code != 200 {
		t.Fatalf("un-complete: %d %s", rec.Code, rec.Body.String())
	}
	if group = savedGroup(t, a); group["completed"] != nil || group["completedAt"] != nil {
		t.Fatalf("flag left behind: %v", group)
	}
	cfg, _ = a.config.Load(context.Background())
	if _, allowed, err := a.monitorFilterConfig(engine.WithOrigin(context.Background(), "history"), cfg, "one", message, nil); err != nil || !allowed {
		t.Fatalf("filter after turning off: allowed=%v err=%v", allowed, err)
	}
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"`+completedChat+`","limit":5}`)
	if j := historyFinished(t, a, res["jobId"].(string)); j.State != "done" {
		t.Fatalf("backfill after turning off: %+v", j)
	}
	if rec = requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"enabled":true}`); rec.Code != 200 {
		t.Fatalf("enable after turning off: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMarkingAChatCompletedStopsItsBackfillAndQueue(t *testing.T) {
	started := make(chan struct{}, 1)
	page := func(ctx context.Context, _ telegram.HistoryRequest) (telegram.HistoryPage, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return telegram.HistoryPage{}, ctx.Err()
	}
	a, token := completedTestApp(t, page)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"`+completedChat+`","limit":0}`)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("backfill did not start")
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,identity,media_type,file_name,file_size,body,created_at,updated_at) VALUES
		('one',?,'Test',901,1,'doc:901','document','a.bin',4,X'01',1,1),
		('one',?,'Test',902,1,'doc:902','document','b.bin',4,X'01',1,1),
		('one','-1000000000077','Other',903,1,'doc:903','document','c.bin',4,X'01',1,1)`, completedChat, completedChat); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer.Exec(`UPDATE tgdl_work SET status='failed',error='old failure' WHERE message_id=902`); err != nil {
		t.Fatal(err)
	}
	rec := requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":true}`)
	if rec.Code != 200 {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body.String())
	}
	out := decodeRecorder(t, rec.Body.Bytes())
	if out["stoppedBackfills"] != float64(1) || out["cancelledDownloads"] != float64(1) {
		t.Fatalf("response %v", out)
	}
	if j := historyFinished(t, a, res["jobId"].(string)); j.State == "done" || !j.Cancelled {
		t.Fatalf("backfill after completing: %+v", j)
	}
	status := func(id int) string {
		var s string
		if err := a.db.Reader.QueryRow(`SELECT status FROM tgdl_work WHERE message_id=?`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// Waiting work of the chat is cancelled; its history and other chats stay.
	if status(901) != "skipped" || status(902) != "failed" || status(903) != "pending" {
		t.Fatalf("statuses %s %s %s", status(901), status(902), status(903))
	}
	// Marking it again changes nothing and stops nothing.
	rec = requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":true}`)
	if out = decodeRecorder(t, rec.Body.Bytes()); rec.Code != 200 || out["stoppedBackfills"] != nil {
		t.Fatalf("second complete: %d %v", rec.Code, out)
	}
}

func TestCompletedFlagMustBeABoolean(t *testing.T) {
	a, token := completedTestApp(t, nil)
	if rec := requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":"yes"}`); rec.Code != 400 {
		t.Fatalf("string flag: %d %s", rec.Code, rec.Body.String())
	}
	// A new chat saved as completed starts with monitoring off.
	if rec := requestPurge(a, token, "PUT", "/api/groups/-1000000000099", `{"enabled":true,"completed":true}`); rec.Code != 200 {
		t.Fatalf("new completed chat: %d %s", rec.Code, rec.Body.String())
	}
	cfg, _ := a.config.Load(context.Background())
	if g := configuredGroupByID(cfg, "-1000000000099"); g["enabled"] != false || g["completed"] != true {
		t.Fatalf("new chat = %v", g)
	}
}

func TestCompletedChatRefusesQueueRetryForwardDownloadAndConfigSave(t *testing.T) {
	a, token := completedTestApp(t, nil)
	if rec := requestPurge(a, token, "PUT", "/api/groups/"+completedChat, `{"completed":true}`); rec.Code != 200 {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body.String())
	}
	// Queue retry keeps the failed row instead of turning it into a skip.
	if rec := requestPurge(a, token, "POST", "/api/queue/"+completedChat+"_7/retry", ``); rec.Code != 409 || decodeRecorder(t, rec.Body.Bytes())["code"] != chatCompletedCode {
		t.Fatalf("queue retry: %d %s", rec.Code, rec.Body.String())
	}
	// The forward fallback never fetches the file again.
	job := forwardJob{groupID: completedChat, messageID: 7, accountID: "one"}
	if err := a.downloadForForward(context.Background(), &job); !errors.Is(err, errChatCompleted) || !job.noAutoRetry {
		t.Fatalf("forward download: %v noAutoRetry=%v", err, job.noAutoRetry)
	}
	// A whole-config save neither clears nor sets the flag.
	if rec := requestPurge(a, token, "POST", "/api/config", `{"groups":[{"id":"`+completedChat+`","completed":false},{"id":"-1000000000099","name":"New","completed":true}]}`); rec.Code != 200 {
		t.Fatalf("config save: %d %s", rec.Code, rec.Body.String())
	}
	cfg, _ := a.config.Load(context.Background())
	if g := configuredGroupByID(cfg, completedChat); g["completed"] != true {
		t.Fatalf("config save cleared the flag: %v", g)
	}
	if g := configuredGroupByID(cfg, "-1000000000099"); g == nil || g["completed"] != nil {
		t.Fatalf("config save set the flag: %v", g)
	}
}

func TestCompletedChatSavedUnderTheOldUnsignedIDIsFound(t *testing.T) {
	a, token := completedTestApp(t, nil)
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	group := configuredGroupByID(cfg, completedChat)
	group["id"], group["completed"], group["enabled"] = "42", true, false
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if rec := requestPurge(a, token, "POST", "/api/history", `{"groupId":"`+completedChat+`","limit":5}`); rec.Code != 409 || decodeRecorder(t, rec.Body.Bytes())["code"] != chatCompletedCode {
		t.Fatalf("backfill by marked id: %d %s", rec.Code, rec.Body.String())
	}
}
