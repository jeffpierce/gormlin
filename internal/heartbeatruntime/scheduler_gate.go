package heartbeatruntime

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// schedulerOffNotes remembers which due schedules were already reported as
// blocked by the cron master switch, so the one-second scan logs each
// episode once instead of every tick. Only the scan goroutine touches it.
type schedulerOffNotes map[seam.OpaqueID]time.Time

// noteSchedulerOff records why a due, enabled heartbeat claimed nothing.
// Admin > General > Cron is the only switch; the panel shows the same cause.
func (s *Service) noteSchedulerOff(schedule seam.HeartbeatSchedule, revision uint64, now time.Time) {
	if s.schedulerOff == nil {
		s.schedulerOff = make(schedulerOffNotes)
	}
	if _, noted := s.schedulerOff[schedule.ScheduleID]; noted {
		return
	}
	s.schedulerOff[schedule.ScheduleID] = now
	s.Logger.Warn("heartbeat.due_blocked", "module", "heartbeat", "receipt", true,
		"schedule_id", schedule.ScheduleID, "standing_agent_id", schedule.StandingAgentID,
		"due_at", schedule.NextDueAt.UTC().Format(time.RFC3339), "config_revision", revision,
		"cause", "cron_scheduler_disabled", "remedy", "Admin > General > Cron > Enable cron scheduler",
		"effect", "no occurrence is claimed; missed intervals coalesce into one occurrence once enabled")
}

// noteSchedulerOn closes a blocked episode when the master switch is on again.
func (s *Service) noteSchedulerOn(schedule seam.HeartbeatSchedule, now time.Time) {
	since, noted := s.schedulerOff[schedule.ScheduleID]
	if !noted {
		return
	}
	delete(s.schedulerOff, schedule.ScheduleID)
	s.Logger.Info("heartbeat.scheduler_resumed", "module", "heartbeat", "receipt", true,
		"schedule_id", schedule.ScheduleID, "blocked_seconds", int64(now.Sub(since)/time.Second))
}
