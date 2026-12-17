package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// #149: a page lost with its connection is asked again inside the run,
// without stopping the backfill for a minutes-long automatic retry.
func TestHistoryAsksAgainForPageLostWithConnection(t *testing.T) {
	old := historyPageRetryDelays
	historyPageRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { historyPageRetryDelays = old }()
	var transfers, lost, refused atomic.Int64
	page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
		switch r.OffsetID {
		case 0:
			return historyMessages(10), nil
		case 10:
			if lost.Add(1) <= 2 {
				return telegram.HistoryPage{}, fmt.Errorf("wait for reconnect: %w", context.DeadlineExceeded)
			}
			return historyMessages(9), nil
		case 9:
			return historyMessages(), nil
		}
		refused.Add(1)
		return telegram.HistoryPage{}, errors.New("unexpected cursor")
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureDisabledHistory(t, a)
	res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0,"mode":"rescan"}`)
	j := historyFinished(t, a, res["jobId"].(string))
	if j.State != "done" || j.Processed != 2 || lost.Load() != 3 || refused.Load() != 0 {
		t.Fatalf("job=%+v lost=%d refused=%d", j, lost.Load(), refused.Load())
	}
}

// A page that keeps failing still ends the run after the inline tries, and
// a refusal that is not a connection problem is not repeated at all.
func TestHistoryInlinePageRetryIsBounded(t *testing.T) {
	old := historyPageRetryDelays
	historyPageRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { historyPageRetryDelays = old }()
	for _, tc := range []struct {
		err   error
		calls int64
	}{
		{fmt.Errorf("wait for reconnect: %w", context.DeadlineExceeded), 3},
		{errors.New("CHANNEL_PRIVATE"), 1},
	} {
		var transfers, calls atomic.Int64
		page := func(_ context.Context, r telegram.HistoryRequest) (telegram.HistoryPage, error) {
			calls.Add(1)
			return telegram.HistoryPage{}, tc.err
		}
		a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: historyFactory(t, page, nil, &transfers)})
		if err != nil {
			t.Fatal(err)
		}
		configureDisabledHistory(t, a)
		cfg, err := a.config.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		ensureMap(cfg, "advanced")["history"] = map[string]any{"autoRetries": 0}
		if err = a.config.Save(context.Background(), cfg); err != nil {
			t.Fatal(err)
		}
		res := historyHTTP(t, a, "POST", "/api/history", `{"groupId":"-1000000000042","limit":0,"mode":"rescan"}`)
		j := historyFinished(t, a, res["jobId"].(string))
		if j.State != "error" || j.Error == nil || !strings.Contains(*j.Error, tc.err.Error()[:10]) || calls.Load() != tc.calls {
			t.Fatalf("err=%v job=%+v calls=%d", tc.err, j, calls.Load())
		}
		a.Close()
	}
}
