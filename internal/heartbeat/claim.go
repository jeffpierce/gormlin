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

func dueAdvance(due, now time.Time, interval int64) time.Time {
	next := due.Add(time.Duration(interval) * time.Second)
	if next.After(now) {
		return next
	}
	missed := int64(now.Sub(next)/(time.Duration(interval)*time.Second)) + 1
	return next.Add(time.Duration(missed*interval) * time.Second)
}

// StableClaimCommandID and stableOccurrenceID make a due sequence replayable
// across a scheduler restart without encoding mutable clock state in identity.
func StableClaimCommandID(scheduleID seam.OpaqueID, revision, dueSequence int64) seam.OpaqueID {
	return stableID("claim", scheduleID, revision, dueSequence)
}

func stableOccurrenceID(scheduleID seam.OpaqueID, revision, dueSequence int64) seam.OpaqueID {
	return stableID("occurrence", scheduleID, revision, dueSequence)
}

func stableID(kind string, scheduleID seam.OpaqueID, revision, sequence int64) seam.OpaqueID {
	sum := sha256.Sum256([]byte(kind + "\x00" + string(scheduleID) + "\x00" + fmt.Sprint(revision) + "\x00" + fmt.Sprint(sequence)))
	return seam.OpaqueID(hex.EncodeToString(sum[:16]))
}

func occurrenceOpen(ctx context.Context, tx *ledger.WriteTx, principal, schedule string) (bool, error) {
	var state, resolution string
	err := tx.QueryRow(ctx, `SELECT state,resolution FROM heartbeat_occurrences WHERE principal_id=? AND schedule_id=? ORDER BY due_sequence DESC LIMIT 1`, principal, schedule).Scan(&state, &resolution)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if state == string(seam.HeartbeatOccurrencePending) {
		return true, nil
	}
	if resolution == string(seam.HeartbeatResolutionCompleted) || resolution == string(seam.HeartbeatResolutionOperatorReleased) {
		return false, nil
	}
	return true, nil
}

func insertOccurrence(ctx context.Context, tx *ledger.WriteTx, o seam.HeartbeatOccurrence) error {
	dest, err := json.Marshal(o.Destination)
	if err != nil {
		return err
	}
	binding, err := json.Marshal(o.Binding)
	if err != nil {
		return err
	}
	var routeModel string
	if o.RouteModel != nil {
		raw, e := json.Marshal(o.RouteModel)
		if e != nil {
			return e
		}
		routeModel = string(raw)
	}
	prompt, err := json.Marshal(o.Prompt)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO heartbeat_occurrences(occurrence_id,principal_id,schedule_id,schedule_revision,due_sequence,due_at,destination_json,binding_json,route_model_json,expected_config_revision,qualified_config_revision,prompt_json,state,resolution,resolution_revision,resolution_reference_id,hold_reason,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, o.OccurrenceID, o.PrincipalID, o.ScheduleID, o.ScheduleRevision, o.DueSequence, o.DueAt.Format(time.RFC3339Nano), string(dest), string(binding), nullText(routeModel), o.ExpectedConfigRevision, o.QualifiedConfigRevision, string(prompt), o.State, o.Resolution, o.ResolutionRevision, nullID(o.ResolutionReferenceID), o.HoldReason, o.CreatedAt.Format(time.RFC3339Nano), o.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func nullID(id seam.OpaqueID) any {
	if id == "" {
		return nil
	}
	return string(id)
}

func (s *Store) ClaimDueTx(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleClaim) (out seam.HeartbeatClaimResult, replayed bool, err error) {
	if err = s.validTx(tx); err != nil {
		return out, false, err
	}
	if !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.ScheduleID) || cmd.ExpectedRevision <= 0 || cmd.Now.IsZero() || !validCoordinate(cmd.CurrentDestination, cmd.CurrentDestination.StandingAgentID) || !validSelection(cmd.CurrentBinding, cmd.CurrentRouteModel) || (cmd.QualifiedConfigRevision == 0 && cmd.QualificationCause == "") {
		return out, false, errors.New("heartbeat: claim coordinates are invalid")
	}
	// A claim command ID is derived from schedule revision and due sequence.
	// Replay returns the frozen result before inspecting this scan's clock or
	// live qualification, so a restart cannot retarget an already claimed due.
	var replayRaw string
	replayErr := tx.QueryRow(ctx, `SELECT result_json FROM heartbeat_commands WHERE principal_id=? AND scope=? AND command_id=?`, string(principal), scopeClaim, string(cmd.CommandID)).Scan(&replayRaw)
	if replayErr == nil {
		err = json.Unmarshal([]byte(replayRaw), &out)
		return out, true, err
	}
	if !errors.Is(replayErr, sql.ErrNoRows) {
		return out, false, replayErr
	}
	digestValue, _, err := digest(scopeClaim, cmd)
	if err != nil {
		return out, false, err
	}
	schedule, err := readSchedule(ctx, tx, string(principal), string(cmd.ScheduleID))
	if err != nil {
		return out, false, err
	}
	if schedule.Revision != cmd.ExpectedRevision {
		return out, false, errors.New("heartbeat: schedule revision conflict")
	}
	if !schedule.Enabled || schedule.NextDueAt.After(cmd.Now.UTC()) {
		out = seam.HeartbeatClaimResult{}
		return saveClaim(ctx, tx, principal, cmd, digestValue, out)
	}
	open, err := occurrenceOpen(ctx, tx, string(principal), string(schedule.ScheduleID))
	if err != nil {
		return out, false, err
	}
	if open {
		return saveClaim(ctx, tx, principal, cmd, digestValue, out)
	}
	// The scheduler qualifies the fixed destination only. Provider selection is
	// resolved by the common inbox turn, independently of schedule provenance.
	hold := cmd.QualificationCause
	if cmd.CurrentDestination.ConversationID != schedule.Destination.ConversationID || cmd.CurrentDestination.StandingAgentID != schedule.Destination.StandingAgentID {
		hold = "destination_changed"
	}
	now := time.Now().UTC()
	dueSequence := schedule.LastDueSequence + 1
	o := seam.HeartbeatOccurrence{SchemaVersion: seam.HeartbeatOccurrenceSchema, OccurrenceID: stableOccurrenceID(schedule.ScheduleID, schedule.Revision, dueSequence), PrincipalID: principal, ScheduleID: schedule.ScheduleID, ScheduleRevision: schedule.Revision, DueSequence: dueSequence, DueAt: schedule.NextDueAt, Destination: cmd.CurrentDestination, Binding: cmd.CurrentBinding, RouteModel: cmd.CurrentRouteModel, ExpectedConfigRevision: schedule.ExpectedConfigRevision, QualifiedConfigRevision: cmd.QualifiedConfigRevision, Prompt: schedule.Prompt, State: seam.HeartbeatOccurrencePending, CreatedAt: now, UpdatedAt: now}
	if hold != "" {
		o.State = seam.HeartbeatOccurrenceHeld
		o.HoldReason = hold
	}
	if err = insertOccurrence(ctx, tx, o); err != nil {
		return out, false, err
	}
	nextDue := dueAdvance(schedule.NextDueAt, cmd.Now.UTC(), schedule.IntervalSeconds)
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET next_due_at=?,last_due_sequence=?,last_occurrence_id=?,last_hold_reason=?,updated_at=? WHERE principal_id=? AND schedule_id=? AND revision=?`, nextDue.Format(time.RFC3339Nano), o.DueSequence, o.OccurrenceID, o.HoldReason, now.Format(time.RFC3339Nano), principal, schedule.ScheduleID, schedule.Revision); err != nil {
		return out, false, err
	}
	out = seam.HeartbeatClaimResult{Claimed: true, Occurrence: &o}
	return saveClaim(ctx, tx, principal, cmd, digestValue, out)
}

func saveClaim(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatScheduleClaim, digestValue string, result seam.HeartbeatClaimResult) (seam.HeartbeatClaimResult, bool, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return result, false, err
	}
	if err = commandWrite(ctx, tx, string(principal), scopeClaim, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return result, false, err
	}
	return result, false, nil
}
