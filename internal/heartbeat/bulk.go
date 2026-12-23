package heartbeat

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PauseAll disables every enabled schedule of the principal and marks it
// paused_by=pause_all. Bound: one pass over the saved schedule set (at most
// maxSchedules per principal) and one settings.json write; nothing changes if
// the write fails.
func (s *Store) PauseAll(_ context.Context, principal seam.OpaqueID) (seam.HeartbeatBulkResult, error) {
	return s.setAll(principal, "pause_all", func(item *seam.HeartbeatSchedule) bool { return item.Enabled },
		func(item *seam.HeartbeatSchedule) {
			item.Enabled, item.PausedBy = false, seam.HeartbeatPausedByPauseAll
		})
}

// ResumeAll re-enables exactly the schedules paused by PauseAll. Individually
// paused schedules stay paused. Same bound as PauseAll.
func (s *Store) ResumeAll(_ context.Context, principal seam.OpaqueID) (seam.HeartbeatBulkResult, error) {
	return s.setAll(principal, "resume_all", func(item *seam.HeartbeatSchedule) bool {
		return !item.Enabled && item.PausedBy == seam.HeartbeatPausedByPauseAll
	}, func(item *seam.HeartbeatSchedule) { item.Enabled, item.PausedBy = true, "" })
}

func (s *Store) setAll(principal seam.OpaqueID, op string, match func(*seam.HeartbeatSchedule) bool, apply func(*seam.HeartbeatSchedule)) (out seam.HeartbeatBulkResult, err error) {
	if err = s.valid(); err != nil || !validID(principal) {
		return out, errors.New("heartbeat: " + op + " identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, err
	}
	now := time.Now().UTC()
	previous := map[string]seam.HeartbeatSchedule{}
	out.ScheduleIDs = []seam.OpaqueID{}
	for id, item := range s.schedules {
		if item.PrincipalID != principal || !match(item) {
			continue
		}
		previous[id] = *item
		apply(item)
		if item.Enabled {
			var timing Timing
			timing, err = NewTiming(item.IntervalSeconds, item.Cron, item.Trigger)
			if err == nil {
				item.NextDueAt, err = s.resumeDue(item.ScheduleID, timing, item.NextDueAt, now)
			}
			if err != nil {
				break
			}
		}
		item.Revision++
		item.UpdatedAt = now
		out.ScheduleIDs = append(out.ScheduleIDs, item.ScheduleID)
	}
	sort.Slice(out.ScheduleIDs, func(i, j int) bool { return out.ScheduleIDs[i] < out.ScheduleIDs[j] })
	out.Changed = len(out.ScheduleIDs)
	if err == nil && out.Changed == 0 {
		s.log.Info("heartbeat."+op, "changed", 0, "schedule_ids", out.ScheduleIDs)
		return out, nil
	}
	if err == nil {
		err = s.persistLocked()
	}
	if err != nil {
		for id, old := range previous {
			*s.schedules[id] = old
		}
		s.log.Error("heartbeat."+op+"_failed", "changed", 0, "cause", err.Error(), "effect", "schedules unchanged; change not saved")
		return seam.HeartbeatBulkResult{}, err
	}
	s.log.Info("heartbeat."+op, "receipt", true, "changed", out.Changed, "schedule_ids", out.ScheduleIDs)
	return out, nil
}
