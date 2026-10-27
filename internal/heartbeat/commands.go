package heartbeat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Create and CreateTx save a new schedule to settings.json. The command ID is
// carried for log correlation only; there is no replay, so a repeated command
// makes a second schedule.
func (s *Store) Create(ctx context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleCreate) (seam.HeartbeatSchedule, bool, error) {
	return s.CreateTx(ctx, nil, principal, cmd)
}

func (s *Store) CreateTx(_ context.Context, _ *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleCreate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.valid(); err != nil || !validID(principal) {
		return out, false, errors.New("heartbeat: create identity is invalid")
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, cmd.ExpectedConfigRevision, cmd.IntervalSeconds, cmd.Prompt, cmd.FirstDueAt); err != nil {
		return out, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, false, err
	}
	count := 0
	for _, item := range s.schedules {
		if item.PrincipalID == principal {
			count++
		}
	}
	if count >= maxSchedules {
		return out, false, errors.New("heartbeat: schedule limit reached")
	}
	now := time.Now().UTC()
	item := &seam.HeartbeatSchedule{SchemaVersion: seam.HeartbeatScheduleSchema, ScheduleID: seam.NewOpaqueID(), PrincipalID: principal, Revision: 1, StandingAgentID: cmd.StandingAgentID, Destination: cmd.Destination, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, IntervalSeconds: cmd.IntervalSeconds, Prompt: cmd.Prompt, Enabled: cmd.Enabled, NextDueAt: cmd.FirstDueAt.UTC(), CreatedAt: now, UpdatedAt: now}
	s.schedules[string(item.ScheduleID)] = item
	if err = s.persistLocked(); err != nil {
		delete(s.schedules, string(item.ScheduleID))
		return out, false, err
	}
	s.log.Info("heartbeat.schedule_created", "schedule_id", item.ScheduleID, "agent_id", item.StandingAgentID, "interval_seconds", item.IntervalSeconds, "enabled", item.Enabled, "command_id", cmd.CommandID)
	return *item, false, nil
}

func (s *Store) Update(ctx context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleUpdate) (seam.HeartbeatSchedule, bool, error) {
	return s.UpdateTx(ctx, nil, principal, cmd)
}

func (s *Store) UpdateTx(_ context.Context, _ *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleUpdate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.valid(); err != nil || !validID(principal) || !validID(cmd.ScheduleID) || cmd.ExpectedRevision <= 0 {
		return out, false, errors.New("heartbeat: update identity is invalid")
	}
	if cmd.NextDueAt != nil && cmd.NextDueAt.IsZero() {
		return out, false, errors.New("heartbeat: next due time is invalid")
	}
	due := time.Now().UTC()
	if cmd.NextDueAt != nil {
		due = cmd.NextDueAt.UTC()
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, cmd.ExpectedConfigRevision, cmd.IntervalSeconds, cmd.Prompt, due); err != nil {
		return out, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, false, err
	}
	item, err := s.scheduleLocked(string(principal), string(cmd.ScheduleID))
	if err != nil {
		return out, false, err
	}
	if item.Revision != cmd.ExpectedRevision {
		return out, false, fmt.Errorf("heartbeat: schedule revision conflict")
	}
	if cmd.NextDueAt == nil {
		due = item.NextDueAt
	}
	previous := *item
	item.Revision++
	item.StandingAgentID, item.Destination, item.Binding, item.RouteModel = cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel
	item.ExpectedConfigRevision, item.IntervalSeconds, item.Prompt, item.Enabled = cmd.ExpectedConfigRevision, cmd.IntervalSeconds, cmd.Prompt, cmd.Enabled
	item.NextDueAt, item.UpdatedAt = due, time.Now().UTC()
	if err = s.persistLocked(); err != nil {
		*item = previous
		return out, false, err
	}
	s.log.Info("heartbeat.schedule_updated", "schedule_id", item.ScheduleID, "revision", item.Revision, "enabled", item.Enabled, "command_id", cmd.CommandID)
	return *item, false, nil
}
