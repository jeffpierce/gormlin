package heartbeat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	scopeCreate  = "heartbeat.schedule.create"
	scopeUpdate  = "heartbeat.schedule.update"
	scopeClaim   = "heartbeat.schedule.claim"
	scopeResolve = "heartbeat.occurrence.resolve"
)

func digest(action string, value any) (string, []byte, error) {
	body, err := json.Marshal(struct {
		Action string `json:"action"`
		Value  any    `json:"value"`
	}{action, value})
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}

func commandRead(ctx context.Context, tx *ledger.WriteTx, principal, scope, id, want string, legacy ...string) (string, bool, error) {
	var got, raw string
	err := tx.QueryRow(ctx, `SELECT request_digest,result_json FROM heartbeat_commands WHERE principal_id=? AND scope=? AND command_id=?`, principal, scope, id).Scan(&got, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	match := got == want
	for _, old := range legacy {
		match = match || got == old
	}
	if !match {
		return "", false, fmt.Errorf("heartbeat: command replay conflict")
	}
	return raw, true, nil
}

func commandWrite(ctx context.Context, tx *ledger.WriteTx, principal, scope, id, requestDigest, result string) error {
	_, err := tx.Exec(ctx, `INSERT INTO heartbeat_commands(principal_id,scope,command_id,request_digest,result_json,created_at) VALUES(?,?,?,?,?,?)`, principal, scope, id, requestDigest, result, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func marshalSchedule(s seam.HeartbeatSchedule) (string, string, string, string, error) {
	dest, err := json.Marshal(s.Destination)
	if err != nil {
		return "", "", "", "", err
	}
	binding, err := json.Marshal(s.Binding)
	if err != nil {
		return "", "", "", "", err
	}
	var routeModel string
	if s.RouteModel != nil {
		raw, e := json.Marshal(s.RouteModel)
		if e != nil {
			return "", "", "", "", e
		}
		routeModel = string(raw)
	}
	prompt, err := json.Marshal(s.Prompt)
	if err != nil {
		return "", "", "", "", err
	}
	return string(dest), string(binding), routeModel, string(prompt), nil
}

func nullText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Store) Create(ctx context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleCreate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.valid(); err != nil || !validID(principal) || !validID(cmd.CommandID) {
		return out, false, errors.New("heartbeat: create identity is invalid")
	}
	if err = validateScheduleInput(cmd.StandingAgentID, cmd.Destination, cmd.Binding, cmd.RouteModel, cmd.ExpectedConfigRevision, cmd.IntervalSeconds, cmd.Prompt, cmd.FirstDueAt); err != nil {
		return out, false, err
	}
	digestValue, _, digestErr := scheduleDigest(scopeCreate, cmd)
	if digestErr != nil {
		return out, false, digestErr
	}
	legacyDigest, _, digestErr := digest(scopeCreate, cmd)
	if digestErr != nil {
		return out, false, digestErr
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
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
	dest, binding, routeModel, prompt, e := marshalSchedule(out)
	if e != nil {
		return out, false, e
	}
	if _, err = tx.Exec(ctx, `INSERT INTO heartbeat_schedules(schedule_id,principal_id,revision,standing_agent_id,destination_json,binding_json,route_model_json,expected_config_revision,interval_seconds,prompt_json,enabled,next_due_at,last_due_sequence,last_hold_reason,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, out.ScheduleID, principal, out.Revision, out.StandingAgentID, dest, binding, nullText(routeModel), out.ExpectedConfigRevision, out.IntervalSeconds, prompt, boolInt(out.Enabled), out.NextDueAt.Format(time.RFC3339Nano), 0, "", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return out, false, err
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return out, false, e
	}
	if err = commandWrite(ctx, tx, string(principal), scopeCreate, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return out, false, err
	}
	err = tx.Commit()
	return out, false, err
}

func (s *Store) Update(ctx context.Context, principal seam.OpaqueID, cmd seam.HeartbeatScheduleUpdate) (out seam.HeartbeatSchedule, replayed bool, err error) {
	if err = s.valid(); err != nil || !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.ScheduleID) || cmd.ExpectedRevision <= 0 {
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
	digestValue, _, digestErr := scheduleDigest(scopeUpdate, cmd)
	if digestErr != nil {
		return out, false, digestErr
	}
	legacyDigest, _, digestErr := digest(scopeUpdate, cmd)
	if digestErr != nil {
		return out, false, digestErr
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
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
	dest, binding, routeModel, prompt, e := marshalSchedule(next)
	if e != nil {
		return out, false, e
	}
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET revision=?,standing_agent_id=?,destination_json=?,binding_json=?,route_model_json=?,expected_config_revision=?,interval_seconds=?,prompt_json=?,enabled=?,next_due_at=?,updated_at=? WHERE principal_id=? AND schedule_id=? AND revision=?`, next.Revision, next.StandingAgentID, dest, binding, nullText(routeModel), next.ExpectedConfigRevision, next.IntervalSeconds, prompt, boolInt(next.Enabled), next.NextDueAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), principal, next.ScheduleID, cmd.ExpectedRevision); err != nil {
		return out, false, err
	}
	out = next
	raw, e := json.Marshal(out)
	if e != nil {
		return out, false, e
	}
	if err = commandWrite(ctx, tx, string(principal), scopeUpdate, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return out, false, err
	}
	err = tx.Commit()
	return out, false, err
}
