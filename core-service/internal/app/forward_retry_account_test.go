package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestManualForwardBackfillUsesTheOnlyConnectedAccount(t *testing.T) {
	ctx := context.Background()
	a, _ := forwardTestApp(t, map[string]any{"enabled": false, "destination": "@Archive"})
	if err := a.setForwardQueuePaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer.ExecContext(ctx, `INSERT INTO downloads(group_id,group_name,message_id,file_name,file_size,status,file_path) VALUES
		('-1000000000123','Source',10,'local.bin',5,'completed','Source/documents/local.bin')`); err != nil {
		t.Fatal(err)
	}
	// connect sets the connected accounts and the chat's chosen forward account
	// (nil means none was chosen).
	connect := func(forwardAccount any, ids ...string) {
		t.Helper()
		cfg, err := a.config.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		list := make([]any, 0, len(ids))
		for _, id := range ids {
			list = append(list, map[string]any{"id": id})
		}
		cfg["accounts"] = list
		group := cfg["groups"].([]any)[0].(map[string]any)
		if forwardAccount == nil {
			delete(group, "forwardAccount")
		} else {
			group["forwardAccount"] = forwardAccount
		}
		if err = a.config.Save(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	token, err := a.sessions.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	backfill := func() *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/forward-queue/backfill", strings.NewReader(`{"groupId":"-1000000000123","destination":"@Archive","limit":10}`))
		req.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		return w
	}

	// Two accounts and none chosen: the operator still has to pick one.
	connect(nil, "acct1", "acct2")
	if w := backfill(); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "forward account") {
		t.Fatalf("two accounts, none chosen: %d %s", w.Code, w.Body.String())
	}

	// One account and none chosen: nothing to choose, so it is used.
	connect(nil, "acct1")
	if w := backfill(); w.Code != http.StatusAccepted {
		t.Fatalf("one account, none chosen: %d %s", w.Code, w.Body.String())
	}
	if err = a.setForwardQueuePaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	job, err := a.claimForward(ctx)
	if err != nil || job == nil || job.accountID != "acct1" {
		t.Fatalf("queued job=%+v err=%v", job, err)
	}
}

func TestSoleAccountIDIgnoresBlankAndMalformedEntries(t *testing.T) {
	cases := []struct {
		name string
		cfg  map[string]any
		want string
	}{
		{"nil config", nil, ""},
		{"no accounts key", map[string]any{}, ""},
		{"wrong type", map[string]any{"accounts": "acct1"}, ""},
		{"blank and malformed entries around one account", map[string]any{"accounts": []any{map[string]any{"id": ""}, "acct0", nil, map[string]any{"id": "acct1"}}}, "acct1"},
		{"two accounts", map[string]any{"accounts": []any{map[string]any{"id": "acct1"}, map[string]any{"id": "acct2"}}}, ""},
	}
	for _, tc := range cases {
		if got := soleAccountID(tc.cfg); got != tc.want {
			t.Errorf("%s: soleAccountID = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestForwardFailureRetriesFiveTimesWithGrowingDelays(t *testing.T) {
	ctx := context.Background()
	a, fake := forwardTestApp(t, map[string]any{"enabled": true, "destination": "@Archive", "captionMode": "native", "scanRoute": "direct"})
	fake.fail(errors.New("Telegram refused the forward"))
	cfg, err := a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, accountID, ok := directScanSettings(cfg, "-1000000000123")
	if !ok {
		t.Fatal("direct scan settings missing")
	}
	if err = a.queueDirectScan(ctx, "-1000000000123", "Source", accountID, settings, cfg, docMessage(851, 123, 995, "retries")); err != nil {
		t.Fatal(err)
	}
	wait := []time.Duration{2 * time.Second, 10 * time.Second, 45 * time.Second, 3 * time.Minute}
	for attempt := 1; attempt <= 5; attempt++ {
		// Make the job due, as it will be once its retry time has passed.
		if _, err = a.db.Writer.ExecContext(ctx, `UPDATE tgdl_forward_queue SET retry_at=0 WHERE message_id=851`); err != nil {
			t.Fatal(err)
		}
		job, err := a.claimForward(ctx)
		if err != nil || job == nil {
			t.Fatalf("attempt %d: claim job=%+v err=%v", attempt, job, err)
		}
		before := time.Now()
		a.forward(ctx, *job)
		var status string
		var retryAt int64
		if err = a.db.Reader.QueryRowContext(ctx, `SELECT status,retry_at FROM tgdl_forward_queue WHERE message_id=851`).Scan(&status, &retryAt); err != nil {
			t.Fatal(err)
		}
		if attempt == 5 {
			if status != "failed" {
				t.Fatalf("after attempt 5 status=%q, want failed", status)
			}
			break
		}
		got := time.UnixMilli(retryAt).Sub(before)
		if status != "pending" || got < wait[attempt-1]-100*time.Millisecond || got > wait[attempt-1]+3*time.Second {
			t.Fatalf("after attempt %d status=%q retry in %v, want pending in %v", attempt, status, got, wait[attempt-1])
		}
	}
	if job, err := a.claimForward(ctx); err != nil || job != nil {
		t.Fatalf("a job that used all attempts was claimed again: job=%+v err=%v", job, err)
	}
}
