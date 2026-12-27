package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// scheduleFixture queues live jobs 1..n with the given sizes, all created
// one minute apart starting at base.
func scheduleFixture(t *testing.T, sizes []int64, base time.Time) *WorkStore {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	for i, size := range sizes {
		id := i + 1
		if _, _, err := s.Enqueue(ctx, "one", Target{}, testMessage(id, 0, int64(id))); err != nil {
			t.Fatal(err)
		}
		if _, err := s.writer.Exec(`UPDATE tgdl_work SET file_size=?,created_at=? WHERE message_id=?`, size, base.Add(time.Duration(i)*time.Minute).UnixMilli(), id); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func claimAll(t *testing.T, s *WorkStore, now time.Time) []int64 {
	t.Helper()
	ctx := context.Background()
	var order []int64
	for {
		w, err := s.Claim(ctx, []string{"one"}, now)
		if err != nil {
			t.Fatal(err)
		}
		if w == nil {
			return order
		}
		order = append(order, w.MessageID)
		if err := s.Finish(ctx, w, nil, false, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSchedulePoliciesOrderPendingJobs(t *testing.T) {
	const mb = 1 << 20
	sizes := []int64{500 * mb, 10 * mb, 900 * mb, 1 * mb, 60 * mb}
	base := time.Now().Add(-10 * time.Minute)
	cases := []struct {
		schedule Schedule
		want     string
	}{
		{Schedule{Policy: ScheduleOrder}, "[1 2 3 4 5]"},
		{Schedule{}, "[1 2 3 4 5]"},
		{Schedule{Policy: "bogus"}, "[1 2 3 4 5]"},
		{Schedule{Policy: ScheduleSmallest}, "[4 2 5 1 3]"},
		{Schedule{Policy: ScheduleLargest}, "[3 1 5 2 4]"},
		{Schedule{Policy: ScheduleThreshold, ThresholdBytes: 50 * mb}, "[2 4 1 3 5]"},
		// Jobs created more than 7 minutes ago (1, 2, 3) have waited too
		// long: they go first, oldest first; the rest smallest first.
		{Schedule{Policy: ScheduleSmallest, MaxWait: 7*time.Minute + 30*time.Second}, "[1 2 3 4 5]"},
		{Schedule{Policy: ScheduleSmallest, MaxWait: 8*time.Minute + 30*time.Second}, "[1 2 4 5 3]"},
	}
	for _, tc := range cases {
		s := scheduleFixture(t, sizes, base)
		s.SetSchedule(tc.schedule)
		if got := fmt.Sprint(claimAll(t, s, time.Now())); got != tc.want {
			t.Errorf("%+v: claim order %s, want %s", tc.schedule, got, tc.want)
		}
	}
}

func TestPriorityLanesBeatPolicyButNotSelfDestructingMedia(t *testing.T) {
	const mb = 1 << 20
	s := scheduleFixture(t, []int64{5 * mb, 1 * mb, 9 * mb, 3 * mb}, time.Now().Add(-time.Hour))
	ctx := context.Background()
	if _, _, err := s.Enqueue(ctx, "one", Target{}, ttlMessage(5, 5, 10)); err != nil {
		t.Fatal(err)
	}
	s.SetSchedule(Schedule{Policy: ScheduleSmallest})
	if ok, err := s.SetPriority(ctx, "-1000000000042_3", PriorityHigh); err != nil || !ok {
		t.Fatalf("high: %v %v", ok, err)
	}
	if ok, err := s.SetPriority(ctx, "-1000000000042_2", PriorityLow); err != nil || !ok {
		t.Fatalf("low: %v %v", ok, err)
	}
	if ok, _ := s.SetPriority(ctx, "-1000000000042_99", PriorityHigh); ok {
		t.Fatal("unknown key accepted")
	}
	if got := fmt.Sprint(claimAll(t, s, time.Now())); got != "[5 3 4 1 2]" {
		t.Fatalf("claim order %s, want TTL, high, smallest normal..., low", got)
	}
	// Finished jobs keep no priority handle.
	if ok, _ := s.SetPriority(ctx, "-1000000000042_3", PriorityLow); ok {
		t.Fatal("priority changed on a finished job")
	}
}

func TestDefaultScheduleStillUsesTheClaimIndex(t *testing.T) {
	s := testStore(t)
	order, args := s.claimOrder(time.Now())
	if len(args) != 0 {
		t.Fatalf("default order has arguments: %v", args)
	}
	rows, err := s.reader.Query(`EXPLAIN QUERY PLAN SELECT id FROM tgdl_work WHERE status='pending' AND paused=0 ORDER BY ` + order + ` LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var detail string
		if err := rows.Scan(new(int), new(int), new(int), &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	joined := strings.Join(plan, "; ")
	if !strings.Contains(joined, "idx_tgdl_work_priority") || strings.Contains(joined, "TEMP B-TREE") {
		t.Fatalf("default claim order no longer comes from its index: %s", joined)
	}
}

func TestParsePriority(t *testing.T) {
	for in, want := range map[string]int{"high": 1, "normal": 0, "low": -1, "1": 1, "-1": -1, "0": 0} {
		if got, ok := ParsePriority(in); !ok || got != want {
			t.Errorf("%q -> %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "urgent", "2", "-2"} {
		if _, ok := ParsePriority(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}

// Size orders choose on a reader and claim on the writer: concurrent
// workers must still claim every job exactly once.
func TestSizeOrderClaimsEachJobOnceUnderConcurrency(t *testing.T) {
	sizes := make([]int64, 60)
	for i := range sizes {
		sizes[i] = int64((i * 7919) % 1000)
	}
	s := scheduleFixture(t, sizes, time.Now().Add(-time.Hour))
	s.SetSchedule(Schedule{Policy: ScheduleSmallest, MaxWait: 90 * time.Minute})
	ctx := context.Background()
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				w, err := s.Claim(ctx, []string{"one"}, time.Now())
				if err != nil {
					t.Error(err)
					return
				}
				if w == nil {
					return
				}
				mu.Lock()
				seen[w.MessageID]++
				mu.Unlock()
				if err := s.Finish(ctx, w, nil, false, time.Time{}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(seen) != len(sizes) {
		t.Fatalf("claimed %d of %d jobs", len(seen), len(sizes))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("job %d claimed %d times", id, n)
		}
	}
}

func TestOutsideTheDownloadHoursOnlyUrgentJobsStart(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	s := scheduleFixture(t, []int64{1, 1, 1, 1}, now.Add(-time.Hour))
	ctx := context.Background()
	if _, _, err := s.Enqueue(ctx, "one", Target{}, ttlMessage(5, 5, 10)); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetPriority(ctx, "-1000000000042_3", PriorityHigh); err != nil || !ok {
		t.Fatalf("high: %v %v", ok, err)
	}
	if _, err := s.writer.Exec(`UPDATE tgdl_work SET origin='url' WHERE message_id=2`); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{ScheduleOrder, ScheduleSmallest} {
		s.SetSchedule(Schedule{Policy: policy, From: 60, To: 420, Zone: time.UTC})
		want := "[5 3 2]"
		if policy == ScheduleSmallest {
			want = "[]"
		}
		if got := fmt.Sprint(claimAll(t, s, now)); got != want {
			t.Fatalf("%s: started %s at noon, want %s", policy, got, want)
		}
	}
	if got := fmt.Sprint(claimAll(t, s, now.Add(13*time.Hour))); got != "[1 4]" {
		t.Fatalf("started %s at 01:00", got)
	}
}
