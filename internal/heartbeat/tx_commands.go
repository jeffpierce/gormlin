package heartbeat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CreateTx and UpdateTx are same-writer variants for host admission. The
// caller owns commit/rollback so endpoint/config/route qualification can be
// joined to the schedule mutation.
func (s *Store) CreateTx(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleCreate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.validTx(tx); err != nil || !validID(principal) || !validID(cmd.CommandID) {
		return out, false, errors.New("heartbeat: create identity is invalid")
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, cmd.ExpectedConfigRevision, cmd.IntervalSeconds, cmd.Prompt, cmd.FirstDueAt); err != nil {
		return out, false, err
	}
	digestValue, _, err := scheduleDigest(scopeCreate, cmd)
	if err != nil {
		return out, false, err
	}
	legacyDigest, _, err := digest(scopeCreate, cmd)
	if err != nil {
		return out, false, err
	}
	if raw, ok, e := commandRead(ctx, tx, string(principal), scopeCreate, string(cmd.CommandID), digestValue, legacyDigest); e != nil {
		return out, false, e
	} else if ok {
		err = json.Unmarshal([]byte(raw), &out)
		return out, true, err
	}
	var count int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM heartbeat_schedules WHERE principal_id=?`, string(principal)).Scan(&count); err != nil {
		return out, false, err
	}
	if count >= maxSchedules {
		return out, false, errors.New("heartbeat: schedule limit reached")
	}
	now := time.Now().UTC()
	out = seam.HeartbeatSchedule{SchemaVersion: seam.HeartbeatScheduleSchema, ScheduleID: seam.NewOpaqueID(), PrincipalID: principal, Revision: 1, StandingAgentID: cmd.StandingAgentID, Destination: cmd.Destination, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, IntervalSeconds: cmd.IntervalSeconds, Prompt: cmd.Prompt, Enabled: cmd.Enabled, NextDueAt: cmd.FirstDueAt.UTC(), CreatedAt: now, UpdatedAt: now}
	dest, binding, routeModel, prompt, err := marshalSchedule(out)
	if err != nil {
		return out, false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO heartbeat_schedules(schedule_id,principal_id,revision,standing_agent_id,destination_json,binding_json,route_model_json,expected_config_revision,interval_seconds,prompt_json,enabled,next_due_at,last_due_sequence,last_hold_reason,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, out.ScheduleID, principal, out.Revision, out.StandingAgentID, dest, binding, nullText(routeModel), out.ExpectedConfigRevision, out.IntervalSeconds, prompt, boolInt(out.Enabled), out.NextDueAt.Format(time.RFC3339Nano), 0, "", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return out, false, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, false, err
	}
	if err = commandWrite(ctx, tx, string(principal), scopeCreate, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return out, false, err
	}
	return out, false, nil
}

func (s *Store) UpdateTx(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleUpdate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.validTx(tx); err != nil || !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.ScheduleID) || cmd.ExpectedRevision <= 0 {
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
	digestValue, _, err := scheduleDigest(scopeUpdate, cmd)
	if err != nil {
		return out, false, err
	}
	legacyDigest, _, err := digest(scopeUpdate, cmd)
	if err != nil {
		return out, false, err
	}
	if raw, ok, e := commandRead(ctx, tx, string(principal), scopeUpdate, string(cmd.CommandID), digestValue, legacyDigest); e != nil {
		return out, false, e
	} else if ok {
		err = json.Unmarshal([]byte(raw), &out)
		return out, true, err
	}
	out, err = readSchedule(ctx, tx, string(principal), string(cmd.ScheduleID))
	if err != nil {
		return out, false, err
	}
	if out.Revision != cmd.ExpectedRevision {
		return out, false, fmt.Errorf("heartbeat: schedule revision conflict")
	}
	if cmd.NextDueAt == nil {
		due = out.NextDueAt
	}
	now := time.Now().UTC()
	next := out
	next.Revision++
	next.StandingAgentID = cmd.StandingAgentID
	next.Destination = cmd.Destination
	next.Binding = cmd.Binding
	next.RouteModel = cmd.RouteModel
	next.ExpectedConfigRevision = cmd.ExpectedConfigRevision
	next.IntervalSeconds = cmd.IntervalSeconds
	next.Prompt = cmd.Prompt
	next.Enabled = cmd.Enabled
	next.NextDueAt = due
	next.UpdatedAt = now
	dest, binding, routeModel, prompt, err := marshalSchedule(next)
	if err != nil {
		return out, false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET revision=?,standing_agent_id=?,destination_json=?,binding_json=?,route_model_json=?,expected_config_revision=?,interval_seconds=?,prompt_json=?,enabled=?,next_due_at=?,updated_at=? WHERE principal_id=? AND schedule_id=? AND revision=?`, next.Revision, next.StandingAgentID, dest, binding, nullText(routeModel), next.ExpectedConfigRevision, next.IntervalSeconds, prompt, boolInt(next.Enabled), next.NextDueAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), principal, next.ScheduleID, cmd.ExpectedRevision); err != nil {
		return out, false, err
	}
	out = next
	raw, err := json.Marshal(out)
	if err != nil {
		return out, false, err
	}
	if err = commandWrite(ctx, tx, string(principal), scopeUpdate, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return out, false, err
	}
	return out, false, nil
}
