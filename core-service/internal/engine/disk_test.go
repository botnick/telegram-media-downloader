package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

// fakeDisk is an injectable free-space function.
type fakeDisk struct{ free atomic.Uint64 }

func (d *fakeDisk) bytes(string) (uint64, error) { return d.free.Load(), nil }

const gib = uint64(1) << 30

func TestSnapshotListsEveryFailedJobBeyondTheRecentWindow(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	const failed, done, skipped = 260, 150, 7
	for i := 1; i <= failed+done+skipped; i++ {
		if _, _, err := s.Enqueue(ctx, "one", Target{ID: "source"}, testMessage(i, 0, int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	// Failures are the oldest rows; 150 newer completions fill the old
	// 100-row window on their own.
	if _, err := s.writer.Exec(`UPDATE tgdl_work SET status=CASE WHEN message_id<=? THEN 'failed' WHEN message_id<=? THEN 'completed' ELSE 'skipped' END,error='boom',updated_at=message_id`, failed, failed+done); err != nil {
		t.Fatal(err)
	}
	c := New(s.writer, s.reader, t.TempDir(), nil, nil, nil, nil)
	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, item := range snap["recent"].([]map[string]any) {
		seen[item["status"].(string)]++
	}
	if seen["failed"] != failed {
		t.Fatalf("snapshot failed rows = %d, want %d (%v)", seen["failed"], failed, seen)
	}
	totals := snap["finishedTotals"].(map[string]int)
	if totals["failed"] != failed || totals["done"] != done || totals["cancelled"] != skipped {
		t.Fatalf("totals = %v", totals)
	}
	if _, ok := snap["disk"].(DiskStatus); !ok {
		t.Fatalf("snapshot has no disk status: %T", snap["disk"])
	}

	// Paging walks every failed row exactly once, newest first.
	keys := map[string]bool{}
	last := int64(1 << 62)
	for offset := 0; ; offset += 100 {
		items, total, err := c.FinishedPage(ctx, "failed", offset, 100)
		if err != nil {
			t.Fatal(err)
		}
		if total != failed {
			t.Fatalf("total = %d", total)
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			if item["status"] != "failed" || item["error"] != "boom" {
				t.Fatalf("item = %v", item)
			}
			at := item["finishedAt"].(int64)
			if at > last {
				t.Fatal("page is not newest first")
			}
			last = at
			keys[item["key"].(string)] = true
		}
	}
	if len(keys) != failed {
		t.Fatalf("paged %d distinct failed rows, want %d", len(keys), failed)
	}
	if _, _, err := c.FinishedPage(ctx, "bogus", 0, 10); err == nil {
		t.Fatal("unknown status accepted")
	}
	items, _, err := c.FinishedPage(ctx, "cancelled", 0, 500)
	if err != nil || len(items) != skipped || items[0]["status"] != "cancelled" {
		t.Fatalf("cancelled page = %d %v", len(items), err)
	}
}

func TestIsDiskFull(t *testing.T) {
	for _, err := range []error{
		syscall.ENOSPC,
		fmt.Errorf("write part: %w", &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}),
		errors.New("copy: write /data/x: no space left on device"),
		errors.New("There is not enough space on the disk."),
	} {
		if !IsDiskFull(err) {
			t.Errorf("IsDiskFull(%v) = false", err)
		}
	}
	for _, err := range []error{nil, errors.New("timeout"), os.ErrNotExist} {
		if IsDiskFull(err) {
			t.Errorf("IsDiskFull(%v) = true", err)
		}
	}
}

func TestDiskGuardPausesBelowThresholdAndResumesWithHysteresis(t *testing.T) {
	disk := &fakeDisk{}
	disk.free.Store(5 * gib)
	now := time.Unix(1000, 0)
	var events []DiskStatus
	var mu sync.Mutex
	g := &diskGuard{now: func() time.Time { return now }}
	g.listener = func(st DiskStatus) { mu.Lock(); events = append(events, st); mu.Unlock() }
	g.configure(t.TempDir()+"/not/created/yet", gib, disk.bytes)
	if !g.allow() {
		t.Fatal("paused with 5 GiB free")
	}
	disk.free.Store(gib / 2)
	if !g.allow() {
		t.Fatal("re-measured before the check interval")
	}
	now = now.Add(diskCheckInterval)
	if g.allow() {
		t.Fatal("not paused with 0.5 GiB free")
	}
	st := g.status()
	if !st.Paused || st.Reason != DiskReasonLow || st.FreeBytes != gib/2 || st.MinFreeBytes != gib {
		t.Fatalf("status = %+v", st)
	}
	// Just over the threshold is inside the hysteresis band: stay paused.
	disk.free.Store(gib + gib/20)
	now = now.Add(diskCheckInterval)
	if g.allow() {
		t.Fatal("resumed inside the hysteresis band")
	}
	disk.free.Store(2 * gib)
	now = now.Add(diskCheckInterval)
	if !g.allow() {
		t.Fatal("did not resume with 2 GiB free")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || !events[0].Paused || events[1].Paused {
		t.Fatalf("events = %+v", events)
	}
}

func TestDiskGuardOverrideAndDisabledThreshold(t *testing.T) {
	disk := &fakeDisk{}
	disk.free.Store(gib / 4)
	g := &diskGuard{}
	g.configure(t.TempDir(), gib, disk.bytes)
	if g.allow() {
		t.Fatal("not paused below threshold")
	}
	if st := g.recheck(false); !st.Paused {
		t.Fatal("check again resumed without space")
	}
	if st := g.recheck(true); st.Paused || !st.Override {
		t.Fatalf("resume anyway = %+v", st)
	}
	if !g.allow() {
		t.Fatal("override did not hold")
	}
	// A disk-full error ends the override.
	g.markFull(0)
	if g.allow() {
		t.Fatal("disk-full error did not pause")
	}
	// minFreeGB 0 turns the threshold off.
	g2 := &diskGuard{}
	g2.configure(t.TempDir(), 0, disk.bytes)
	if !g2.allow() || g2.status().Enabled {
		t.Fatalf("disabled guard = %+v", g2.status())
	}
}

func TestDiskFullRequeuesWithoutSpendingAttemptsAndResumesWhenSpaceReturns(t *testing.T) {
	oldInterval, oldHold := diskCheckInterval, diskFullHold
	diskCheckInterval, diskFullHold = 0, 50*time.Millisecond
	t.Cleanup(func() { diskCheckInterval, diskFullHold = oldInterval, oldHold })

	ctx := context.Background()
	s := testStore(t)
	if _, _, err := s.Enqueue(ctx, "one", Target{}, testMessage(1, 1, 1)); err != nil {
		t.Fatal(err)
	}
	factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return &readyAccount{}, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	disk := &fakeDisk{}
	disk.free.Store(10 * gib) // a stale reading: the write still fails
	var calls atomic.Int64
	var full atomic.Bool
	full.Store(true)
	sink := func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error {
		calls.Add(1)
		if full.Load() {
			disk.free.Store(0)
			return fmt.Errorf("publish: %w", &os.PathError{Op: "write", Path: "part", Err: syscall.ENOSPC})
		}
		return nil
	}
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
	var paused, resumed atomic.Int64
	c.SetDiskListener(func(st DiskStatus) {
		if st.Paused {
			paused.Add(1)
		} else {
			resumed.Add(1)
		}
	})
	c.SetDiskGuard(t.TempDir(), gib, disk.bytes)
	// One allowed attempt: an ordinary error would fail the job at once.
	if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx)

	var status string
	var attempts int
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if err := s.reader.QueryRow(`SELECT status,attempts FROM tgdl_work`).Scan(&status, &attempts); err != nil {
				t.Fatal(err)
			}
			if ok() {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("%s: status=%s attempts=%d calls=%d disk=%+v", what, status, attempts, calls.Load(), c.DiskStatus())
	}
	waitFor("requeued after ENOSPC", func() bool { return calls.Load() == 1 && status == "pending" && c.DiskStatus().Paused })
	if attempts != 0 {
		t.Fatalf("disk-full spent an attempt: attempts=%d", attempts)
	}
	if st := c.DiskStatus(); st.Reason != DiskReasonFull {
		t.Fatalf("reason = %q", st.Reason)
	}
	// Still no space: nothing is claimed, well past the hold time.
	time.Sleep(150 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("claimed while the disk was full: calls=%d", calls.Load())
	}
	// Space comes back: the queue resumes by itself and the job completes.
	full.Store(false)
	disk.free.Store(10 * gib)
	waitFor("completed after space returned", func() bool { return status == "completed" })
	if calls.Load() != 2 || paused.Load() == 0 || resumed.Load() == 0 {
		t.Fatalf("calls=%d paused events=%d resumed events=%d", calls.Load(), paused.Load(), resumed.Load())
	}
}
