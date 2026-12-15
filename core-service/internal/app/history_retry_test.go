package app

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBackfillRetriesFromItsCursorAfterAStall(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	setRetries := func(n int) {
		cfg, err := a.config.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg["advanced"] = map[string]any{"history": map[string]any{"autoRetries": n}}
		if err := a.config.Save(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	a.historyMu.Lock()
	a.historyJobs["h1"] = &historyJob{ID: "h1", State: "running"}
	a.historyMu.Unlock()
	stall := errors.New("history queue made no progress before the stall deadline")
	noWait := func(int) time.Duration { return time.Millisecond }

	// Three stalls with progress between them, then success: never gives
	// up, because each run moved the backfill forward.
	setRetries(1)
	runs := 0
	var seen []*historyRetry
	run := func(context.Context, string) error {
		a.historyMu.Lock()
		seen = append(seen, a.historyJobs["h1"].Retry)
		a.historyJobs["h1"].Processed += 1000
		a.historyMu.Unlock()
		runs++
		if runs <= 3 {
			return stall
		}
		return nil
	}
	if err := a.runHistoryRetrying(ctx, "h1", run, noWait); err != nil || runs != 4 {
		t.Fatalf("err=%v runs=%d", err, runs)
	}
	for i, r := range seen {
		if r != nil {
			t.Fatalf("run %d started with a pending retry %+v", i+1, r)
		}
	}

	// Failures in a row without progress stop after autoRetries.
	setRetries(2)
	runs = 0
	stuck := func(context.Context, string) error { runs++; return stall }
	if err := a.runHistoryRetrying(ctx, "h1", stuck, noWait); !errors.Is(err, stall) || runs != 3 {
		t.Fatalf("err=%v runs=%d, want 1 run + 2 retries", err, runs)
	}

	// 0 turns retries off; a removed chat is never retried.
	setRetries(0)
	runs = 0
	if err := a.runHistoryRetrying(ctx, "h1", stuck, noWait); runs != 1 || err == nil {
		t.Fatalf("retries off: runs=%d", runs)
	}
	setRetries(5)
	runs = 0
	removed := func(context.Context, string) error { runs++; return errors.New("history group was removed") }
	if err := a.runHistoryRetrying(ctx, "h1", removed, noWait); runs != 1 || err == nil {
		t.Fatalf("permanent error retried: runs=%d", runs)
	}

	// Cancelling during the wait ends it at once and clears the retry.
	cctx, cancel := context.WithCancel(ctx)
	runs = 0
	done := make(chan error, 1)
	go func() {
		done <- a.runHistoryRetrying(cctx, "h1", stuck, func(int) time.Duration { return time.Hour })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.historyMu.Lock()
		r := a.historyJobs["h1"].Retry
		a.historyMu.Unlock()
		if r != nil {
			if r.Attempt != 1 || r.Max != 5 || r.Error != stall.Error() || r.At <= time.Now().UnixMilli() {
				t.Fatalf("retry %+v", r)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no retry was scheduled")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	if a.historyJobs["h1"].Retry != nil {
		t.Fatal("retry left on a cancelled job")
	}
}

func TestHistoryRetryDelayBacksOff(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i, w := range want {
		if got := historyRetryDelay(i + 1); got != w {
			t.Errorf("retry %d: %s, want %s", i+1, got, w)
		}
	}
}
