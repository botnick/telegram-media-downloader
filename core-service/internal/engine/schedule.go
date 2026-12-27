package engine

import (
	"context"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"
)

// Download scheduling (#140). The claim order always keeps these lanes:
//
//	0 self-destructing media (it may vanish before its turn)
//	1 jobs an operator marked high priority
//	2 live and explicit requests
//	3 history backfill
//	4 jobs an operator marked low priority
//
// Inside a lane the schedule policy decides. "order" (the default) keeps
// the queue order and is served straight from idx_tgdl_work_priority. The
// size policies sort the pending rows; a job that has waited longer than
// MaxWait is served first, oldest first, so a steady stream of small files
// cannot hold a large one back for ever.
const claimPriority = `CASE WHEN ttl_seconds>0 THEN 0 WHEN priority>0 THEN 1 WHEN priority<0 THEN 4 WHEN origin='history' THEN 3 ELSE 2 END`

const (
	ScheduleOrder     = "order"
	ScheduleSmallest  = "smallest"
	ScheduleLargest   = "largest"
	ScheduleThreshold = "threshold"
)

// ValidSchedulePolicy reports whether name is a known schedule policy.
func ValidSchedulePolicy(name string) bool {
	switch name {
	case ScheduleOrder, ScheduleSmallest, ScheduleLargest, ScheduleThreshold:
		return true
	}
	return false
}

type Schedule struct {
	Policy         string
	ThresholdBytes int64         // ScheduleThreshold: files below this size go first
	MaxWait        time.Duration // size policies: 0 never promotes waiting jobs
	// Download hours: minutes after midnight in Zone, may pass midnight.
	// From == To or no Zone downloads all day.
	From, To int
	Zone     *time.Location
}

// Open reports whether waiting downloads may start at now.
func (s Schedule) Open(now time.Time) bool {
	if s.Zone == nil || s.From == s.To {
		return true
	}
	local := now.In(s.Zone)
	minute := local.Hour()*60 + local.Minute()
	if s.From < s.To {
		return minute >= s.From && minute < s.To
	}
	return minute >= s.From || minute < s.To
}

func (s Schedule) hoursStatus(now time.Time) map[string]any {
	if s.Zone == nil || s.From == s.To {
		return map[string]any{"enabled": false, "open": true}
	}
	clock := func(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }
	return map[string]any{"enabled": true, "open": s.Open(now), "from": clock(s.From), "to": clock(s.To), "timezone": s.Zone.String()}
}

// outsideHours is what still starts outside the download hours: media that
// may vanish, jobs marked high priority and links and stories asked for now.
const outsideHours = ` AND (ttl_seconds>0 OR priority>0 OR origin IN ('url','stories'))`

func (s Schedule) normalized() Schedule {
	if !ValidSchedulePolicy(s.Policy) {
		s.Policy = ScheduleOrder
	}
	if s.Policy == ScheduleThreshold && s.ThresholdBytes <= 0 {
		s.Policy = ScheduleOrder
	}
	if s.MaxWait < 0 {
		s.MaxWait = 0
	}
	return s
}

type scheduleHolder struct{ p atomic.Pointer[Schedule] }

func (h *scheduleHolder) get() Schedule {
	if s := h.p.Load(); s != nil {
		return *s
	}
	return Schedule{Policy: ScheduleOrder}
}

// SetSchedule changes the order of every pending job from the next claim on;
// running downloads are not touched.
func (s *WorkStore) SetSchedule(schedule Schedule) {
	schedule = schedule.normalized()
	s.schedule.p.Store(&schedule)
}

func (s *WorkStore) Schedule() Schedule { return s.schedule.get() }

// claimOrder returns the ORDER BY clause of the claim and its arguments.
func (s *WorkStore) claimOrder(now time.Time) (string, []any) {
	sch := s.schedule.get()
	if sch.Policy == ScheduleOrder {
		return claimPriority + `,id`, nil
	}
	order, args := claimPriority, []any{}
	if sch.MaxWait > 0 {
		cutoff := now.Add(-sch.MaxWait).UnixMilli()
		order += `,CASE WHEN created_at<=? THEN 0 ELSE 1 END,CASE WHEN created_at<=? THEN id ELSE 0 END`
		args = append(args, cutoff, cutoff)
	}
	switch sch.Policy {
	case ScheduleSmallest:
		order += `,file_size`
	case ScheduleLargest:
		order += `,file_size DESC`
	case ScheduleThreshold:
		order += `,CASE WHEN file_size<? THEN 0 ELSE 1 END`
		args = append(args, sch.ThresholdBytes)
	}
	return order + `,id`, args
}

// Job priorities set from the dashboard.
const (
	PriorityLow    = -1
	PriorityNormal = 0
	PriorityHigh   = 1
)

// SetPriority changes a queued or running job's priority. It decides when a
// queued job starts; a running download keeps going.
func (s *WorkStore) SetPriority(ctx context.Context, key string, priority int) (bool, error) {
	priority = max(PriorityLow, min(PriorityHigh, priority))
	result, err := s.writer.ExecContext(ctx, `UPDATE tgdl_work SET priority=?,updated_at=? WHERE group_id||'_'||message_id=? AND status IN ('pending','processing')`, priority, time.Now().UnixMilli(), key)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (c *Controller) SetSchedule(schedule Schedule) {
	c.work.SetSchedule(schedule)
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run != nil {
		c.wake(run)
	}
}

// DownloadsOpen reports whether queued downloads may start now.
func (c *Controller) DownloadsOpen() bool { return c.work.Schedule().Open(time.Now()) }

// SetPriority works while the engine is stopped too: it only changes the
// order in which queued jobs will start.
func (c *Controller) SetPriority(ctx context.Context, key string, priority int) (bool, error) {
	ok, err := c.work.SetPriority(ctx, key, priority)
	if err == nil {
		c.mu.Lock()
		run := c.run
		c.mu.Unlock()
		if run != nil {
			c.wake(run)
		}
	}
	return ok, err
}

// ParsePriority accepts high, normal, low or -1, 0, 1.
func ParsePriority(v string) (int, bool) {
	switch v {
	case "high":
		return PriorityHigh, true
	case "normal":
		return PriorityNormal, true
	case "low":
		return PriorityLow, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < PriorityLow || n > PriorityHigh {
		return 0, false
	}
	return n, true
}

// Schedule returns the active download schedule.
func (c *Controller) Schedule() Schedule { return c.work.Schedule() }
