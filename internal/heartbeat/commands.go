package heartbeat

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Create saves a new schedule. configRevision is the live configuration revision the
// caller qualified it against (heartbeatruntime stamps it; no caller supplies it), saved as
// the schedule's provenance.
func (s *Store) Create(_ context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleCreate, configRevision uint64) (out seam.HeartbeatSchedule, err error) {
	if err = s.valid(); err != nil || !validID(principal) {
		return out, errors.New("heartbeat: create identity is invalid")
	}
	timing, err := NewTiming(cmd.IntervalSeconds, cmd.Cron, cmd.Trigger)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	due := cmd.FirstDueAt.UTC()
	if timing.IsTrigger() {
		// A trigger schedule is not due until a notice fires it; the
		// caller's first_due_at does not apply.
		due = time.Time{}
	} else if timing.IsCron() {
		// A cron schedule is first due at its next fire time; the caller's
		// first_due_at does not apply.
		if due, err = timing.First(now); err != nil {
			return out, err
		}
		due = due.UTC()
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, configRevision, timing, cmd.Prompt, due); err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, err
	}
	count := 0
	for _, item := range s.schedules {
		if item.PrincipalID == principal {
			count++
		}
	}
	if count >= maxSchedules {
		return out, errors.New("heartbeat: schedule limit reached")
	}
	item := &seam.HeartbeatSchedule{SchemaVersion: seam.HeartbeatScheduleSchema, ScheduleID: seam.NewOpaqueID(), PrincipalID: principal, Revision: 1, StandingAgentID: cmd.StandingAgentID, Destination: cmd.Destination, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: configRevision, IntervalSeconds: cmd.IntervalSeconds, Cron: cmd.Cron, Trigger: timing.Trigger(), Prompt: cmd.Prompt, Enabled: cmd.Enabled, NextDueAt: due, CreatedAt: now, UpdatedAt: now}
	s.schedules[string(item.ScheduleID)] = item
	if err = s.persistLocked(); err != nil {
		delete(s.schedules, string(item.ScheduleID))
		return out, err
	}
	s.log.Info("heartbeat.schedule_created", append(append([]any{"schedule_id", item.ScheduleID, "agent_id", item.StandingAgentID}, timingFields(item)...),
		"next_due_at", item.NextDueAt, "enabled", item.Enabled, "command_id", cmd.CommandID)...)
	out = *item
	out.Trigger = cloneTrigger(item.Trigger)
	return out, nil
}

// Delete removes a schedule. Its in-memory occurrences stay: a wake already
// admitted for it must still validate its producer and finish.
func (s *Store) Delete(_ context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleDelete) error {
	if err := s.valid(); err != nil || !validID(principal) || !validID(cmd.ScheduleID) {
		return errors.New("heartbeat: delete identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	item, err := s.scheduleLocked(string(principal), string(cmd.ScheduleID))
	if err != nil {
		return err
	}
	delete(s.schedules, string(cmd.ScheduleID))
	s.alertsMoved = s.alertsMoved || item.BadRun != nil
	if err = s.persistLocked(); err != nil {
		s.schedules[string(cmd.ScheduleID)] = item
		return err
	}
	s.log.Info("heartbeat.schedule_deleted", "receipt", true, "schedule_id", cmd.ScheduleID, "principal_id", principal, "revision", item.Revision, "command_id", cmd.CommandID)
	return nil
}

// Update replaces one schedule's settings; configRevision is as for Create.
func (s *Store) Update(_ context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleUpdate, configRevision uint64) (out seam.HeartbeatSchedule, err error) {
	if err = s.valid(); err != nil || !validID(principal) || !validID(cmd.ScheduleID) {
		return out, errors.New("heartbeat: update identity is invalid")
	}
	if cmd.NextDueAt != nil && cmd.NextDueAt.IsZero() {
		return out, errors.New("heartbeat: next due time is invalid")
	}
	timing, err := NewTiming(cmd.IntervalSeconds, cmd.Cron, cmd.Trigger)
	if err != nil {
		return out, err
	}
	if timing.IsTrigger() && cmd.NextDueAt != nil {
		return out, errors.New("heartbeat: next_due_at cannot be set on a trigger schedule; only a notice makes it due")
	}
	due := time.Now().UTC()
	if cmd.NextDueAt != nil {
		due = cmd.NextDueAt.UTC()
	}
	if timing.IsTrigger() {
		// Saving a trigger schedule leaves it not due, including one a notice
		// had made due and the scheduler had not claimed yet.
		due = time.Time{}
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, configRevision, timing, cmd.Prompt, due); err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, err
	}
	item, err := s.scheduleLocked(string(principal), string(cmd.ScheduleID))
	if err != nil {
		return out, err
	}
	if cmd.NextDueAt == nil && !timing.IsTrigger() {
		due = item.NextDueAt
		if item.IntervalSeconds != cmd.IntervalSeconds || item.Cron != cmd.Cron {
			// The timing changed: the old due time no longer means anything.
			if due, err = timing.First(time.Now()); err != nil {
				return out, err
			}
			due = due.UTC()
		}
	}
	if !item.Enabled && cmd.Enabled && item.IntervalSeconds == cmd.IntervalSeconds && item.Cron == cmd.Cron {
		if due, err = s.resumeDue(item.ScheduleID, timing, due, time.Now().UTC()); err != nil {
			return out, err
		}
	}
	previous := *item
	item.PausedBy = ""
	if !cmd.Enabled {
		item.PausedBy = seam.HeartbeatPausedByOperator
	}
	item.Revision++
	item.StandingAgentID, item.Destination, item.Binding, item.RouteModel = cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel
	item.ExpectedConfigRevision, item.IntervalSeconds, item.Cron, item.Prompt, item.Enabled = configRevision, cmd.IntervalSeconds, cmd.Cron, cmd.Prompt, cmd.Enabled
	item.Trigger = timing.Trigger()
	item.NextDueAt, item.UpdatedAt = due, time.Now().UTC()
	s.alertsMoved = s.alertsMoved || item.BadRun != nil // the alert names the agent and the prompt
	if err = s.persistLocked(); err != nil {
		*item = previous
		return out, err
	}
	s.log.Info("heartbeat.schedule_updated", append(append([]any{"schedule_id", item.ScheduleID, "revision", item.Revision, "enabled", item.Enabled}, timingFields(item)...),
		"next_due_at", item.NextDueAt, "command_id", cmd.CommandID)...)
	return s.scheduleView(item), nil
}
