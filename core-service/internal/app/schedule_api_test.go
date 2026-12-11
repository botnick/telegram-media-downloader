package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
)

func adminPost(t *testing.T, a *App, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w
}

func TestDownloadScheduleConfigIsValidatedAndApplied(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := a.monitor.Schedule(); got.Policy != engine.ScheduleOrder {
		t.Fatalf("default schedule %+v", got)
	}
	for _, bad := range []string{
		`"fast"`, `{"policy":"random"}`, `{"policy":1}`, `{"thresholdMB":0}`, `{"thresholdMB":-5}`,
		`{"maxWaitMin":-1}`, `{"maxWaitMin":1.5}`, `{"maxWaitMin":20000}`,
	} {
		if w := adminPost(t, a, "/api/config", `{"download":{"schedule":`+bad+`}}`); w.Code != 400 {
			t.Errorf("%s accepted: %d %s", bad, w.Code, w.Body.String())
		}
	}
	client := a.hub.Add("admin")
	defer a.hub.Remove(client)
	if w := adminPost(t, a, "/api/config", `{"download":{"schedule":{"policy":"threshold","thresholdMB":50,"maxWaitMin":30}}}`); w.Code != 200 {
		t.Fatalf("save=%d %s", w.Code, w.Body.String())
	}
	want := engine.Schedule{Policy: engine.ScheduleThreshold, ThresholdBytes: 50 << 20, MaxWait: 30 * time.Minute}
	if got := a.monitor.Schedule(); got != want {
		t.Fatalf("applied %+v, want %+v", got, want)
	}
	event := payloadOf(t, waitQueueEvent(t, client, "queue_changed", map[string]int{}))
	if event["op"] != "schedule" {
		t.Fatalf("event %v", event)
	}
}

func TestQueuePriorityRequestsAreValidated(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if w := adminPost(t, a, "/api/queue/-100_1/priority", `{"priority":"urgent"}`); w.Code != 400 {
		t.Fatalf("bad priority=%d", w.Code)
	}
	// The engine is stopped: priorities still apply to the stored queue.
	w := adminPost(t, a, "/api/queue/-100_1/priority", `{"priority":"high"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"success":false`) {
		t.Fatalf("unknown key=%d %s", w.Code, w.Body.String())
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,identity,media_type,file_name,file_size,body,created_at,updated_at)
 VALUES('one','-100','Chat',1,1,'doc:1','document','a.bin',4,X'01',1,1),('one','-100','Chat',2,1,'doc:2','document','b.bin',4,X'01',1,1)`); err != nil {
		t.Fatal(err)
	}
	if w := adminPost(t, a, "/api/queue/-100_1/priority", `{"priority":"high"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"success":true`) {
		t.Fatalf("set=%d %s", w.Code, w.Body.String())
	}
	if w := adminPost(t, a, "/api/queue/batch", `{"keys":["-100_1","-100_2","-100_9"],"action":"priority","priority":"low"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":2`) {
		t.Fatalf("batch=%d %s", w.Code, w.Body.String())
	}
	if w := adminPost(t, a, "/api/queue/batch", `{"keys":["-100_1"],"action":"priority","priority":"top"}`); w.Code != 400 {
		t.Fatalf("bad batch priority=%d", w.Code)
	}
	// Other batch actions still need the running engine.
	if w := adminPost(t, a, "/api/queue/batch", `{"keys":["-100_1"],"action":"pause"}`); w.Code != http.StatusConflict {
		t.Fatalf("pause with stopped engine=%d", w.Code)
	}
	var low int
	if err := a.db.Reader.QueryRow(`SELECT COUNT(*) FROM tgdl_work WHERE priority=-1`).Scan(&low); err != nil || low != 2 {
		t.Fatalf("low=%d %v", low, err)
	}
}
