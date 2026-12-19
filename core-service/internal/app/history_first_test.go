package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// recordedHistoryRequests collects the requests the runner sends to Telegram.
type recordedHistoryRequests struct {
	mu   sync.Mutex
	list []telegram.HistoryRequest
}

func (r *recordedHistoryRequests) add(request telegram.HistoryRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, request)
}

func (r *recordedHistoryRequests) snapshot() []telegram.HistoryRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]telegram.HistoryRequest(nil), r.list...)
}

func TestHistoryFromFirstWalksOldestToNewest(t *testing.T) {
	var transfers atomic.Int64
	var seen recordedHistoryRequests
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		seen.add(r)
		switch r.OffsetID {
		case 0:
			return historyMessages(1, 2), nil
		case 2:
			return historyMessages(3), nil
		case 3:
			return historyMessages(), nil
		}
		return telegram.HistoryPage{}, fmt.Errorf("unexpected offset %d", r.OffsetID)
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0,"mode":"from-first"}`)
	if res["mode"] != "from-first" {
		t.Fatalf("response %v", res)
	}
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.Mode != "from-first" || j.Processed != 3 || j.Downloaded != 3 {
		t.Fatalf("job=%+v", j)
	}
	waitHistoryDownloads(t, a, 3)
	requests := seen.snapshot()
	if len(requests) != 3 {
		t.Fatalf("requests=%+v", requests)
	}
	for i, offset := range []int{0, 2, 3} {
		r := requests[i]
		if !r.Oldest || r.OffsetID != offset || r.MinID != 0 || r.OffsetDate != 0 || r.MinDate != 0 {
			t.Fatalf("request %d = %+v, want an oldest-first request after message %d", i, r, offset)
		}
	}
}

func TestHistoryFromFirstStartsAfterOffsetAndKeepsItsMode(t *testing.T) {
	var transfers atomic.Int64
	var seen recordedHistoryRequests
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		seen.add(r)
		return historyMessages(), nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	// Any other mode turns an offset into a rescan; from-first must not.
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","mode":"from-first","offsetId":500}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.Mode != "from-first" {
		t.Fatalf("job=%+v", j)
	}
	requests := seen.snapshot()
	if len(requests) != 1 || !requests[0].Oldest || requests[0].OffsetID != 500 {
		t.Fatalf("requests=%+v", requests)
	}
}

func TestHistoryFromFirstHonorsTheLimit(t *testing.T) {
	var transfers atomic.Int64
	var seen recordedHistoryRequests
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		seen.add(r)
		var ids []int
		for id := r.OffsetID + 1; id <= 5 && len(ids) < r.Limit; id++ {
			ids = append(ids, id)
		}
		return historyMessages(ids...), nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":2,"mode":"from-first"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.Processed != 2 {
		t.Fatalf("job=%+v", j)
	}
	if requests := seen.snapshot(); len(requests) == 0 || requests[0].Limit != 2 || !requests[0].Oldest {
		t.Fatalf("requests=%+v", requests)
	}
}

func TestHistoryFromFirstStopsWhenTheCursorMovesBackwards(t *testing.T) {
	var transfers atomic.Int64
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		if r.OffsetID == 0 {
			return historyMessages(5), nil
		}
		// An oldest-first walk must never return a message at or below its cursor.
		return historyMessages(4), nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0,"mode":"from-first"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "error" || j.Processed != 1 || j.Error == nil || !strings.Contains(*j.Error, "did not advance") {
		t.Fatalf("job=%+v", j)
	}
}

func TestHistoryOtherModesStillRequireAFallingCursor(t *testing.T) {
	var transfers atomic.Int64
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		if r.Oldest {
			t.Errorf("newest-first mode sent an oldest-first request: %+v", r)
		}
		if r.OffsetID == 0 {
			return historyMessages(5), nil
		}
		return historyMessages(6), nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0,"mode":"rescan"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "error" || j.Error == nil || !strings.Contains(*j.Error, "did not advance") {
		t.Fatalf("job=%+v", j)
	}
}

func TestHistoryFromFirstRejectsADateWindow(t *testing.T) {
	a, _ := socketTestApp(t)
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"groupId":"-1000000000042","mode":"from-first","offsetDate":"2024-03-02"}`,
		`{"groupId":"-1000000000042","mode":"from-first","minDate":"2024-03-01"}`,
		`{"groupId":"-1000000000042","mode":"from-first","minDate":"2024-03-01","offsetDate":"2024-03-05"}`,
	} {
		if rec := requestPurge(a, token, "POST", "/api/history", body); rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

// disableHistoryAutoRetry makes a failed run end at once instead of waiting
// to start again (#134), so the test sees its error.
func disableHistoryAutoRetry(t *testing.T, a *App) {
	t.Helper()
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ensureMap(cfg, "advanced")["history"] = map[string]any{"autoRetries": 0}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}

// A "start from message" with from-first begins at that message, included,
// and goes newer.
func TestHistoryFromFirstStartsAtTheChosenMessage(t *testing.T) {
	var transfers atomic.Int64
	var seen recordedHistoryRequests
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		seen.add(r)
		var ids []int
		for id := r.OffsetID + 1; id <= 9 && len(ids) < r.Limit; id++ {
			ids = append(ids, id)
		}
		return historyMessages(ids...), nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	disableHistoryAutoRetry(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":3,"mode":"from-first","startFrom":"5"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.Processed != 3 || j.StartID != 5 || j.cursor != 7 {
		t.Fatalf("job=%+v cursor=%d", j, j.cursor)
	}
	if requests := seen.snapshot(); len(requests) == 0 || requests[0].OffsetID != 4 || !requests[0].Oldest {
		t.Fatalf("requests=%+v", requests)
	}
}

// from-first as the saved default must not refuse a request that only sends
// a date window: that request runs as pull-older.
func TestHistoryFromFirstDefaultWithDatesRunsPullOlder(t *testing.T) {
	var transfers atomic.Int64
	var seen recordedHistoryRequests
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		seen.add(r)
		return telegram.HistoryPage{Done: true}, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ensureMap(cfg, "advanced")["history"] = map[string]any{"defaultMode": "from-first", "autoRetries": 0}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if res := historyHTTP(t, a, "GET", "/api/history/defaults", ""); res["defaultMode"] != "from-first" {
		t.Fatalf("defaults=%v", res)
	}
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":5,"minDate":"2024-03-01"}`)
	if res["mode"] != "pull-older" {
		t.Fatalf("mode=%v", res["mode"])
	}
	historyFinished(t, a, res["jobId"].(string))
	res = historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":5}`)
	if res["mode"] != "from-first" {
		t.Fatalf("mode=%v", res["mode"])
	}
	historyFinished(t, a, res["jobId"].(string))
	if requests := seen.snapshot(); len(requests) != 2 || requests[0].Oldest || !requests[1].Oldest {
		t.Fatalf("requests=%+v", requests)
	}
}
