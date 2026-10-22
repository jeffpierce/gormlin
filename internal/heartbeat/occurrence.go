package heartbeat

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AttachOccurrenceTx(ctx context.Context, tx *ledger.WriteTx, principal, occurrenceID, wakeOriginID seam.OpaqueID) (out seam.HeartbeatOccurrence, err error) {
	if err = s.validTx(tx); err != nil {
		return out, err
	}
	if !validID(principal) || !validID(occurrenceID) || !validID(wakeOriginID) {
		return out, errors.New("heartbeat: occurrence attachment is invalid")
	}
	out, err = readOccurrence(ctx, tx, string(principal), string(occurrenceID))
	if err != nil {
		return out, err
	}
	if out.WakeOriginID != "" {
		if out.WakeOriginID != wakeOriginID || out.EnrollmentSequence != 0 {
			return out, errors.New("heartbeat: occurrence attachment conflict")
		}
		return out, nil
	}
	if out.State == seam.HeartbeatOccurrenceHeld {
		return out, errors.New("heartbeat: held occurrence requires explicit resolution")
	}
	now := time.Now().UTC()
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_occurrences SET state=?,wake_origin_id=?,enrollment_sequence=NULL,updated_at=? WHERE principal_id=? AND occurrence_id=? AND wake_origin_id IS NULL`, seam.HeartbeatOccurrenceEnrolled, wakeOriginID, now.Format(time.RFC3339Nano), principal, occurrenceID); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET last_wake_origin_id=?,last_enrollment_sequence=NULL,updated_at=? WHERE principal_id=? AND schedule_id=?`, wakeOriginID, now.Format(time.RFC3339Nano), principal, out.ScheduleID); err != nil {
		return out, err
	}
	out.State = seam.HeartbeatOccurrenceEnrolled
	out.WakeOriginID = wakeOriginID
	out.EnrollmentSequence = 0
	out.UpdatedAt = now
	return out, nil
}

func validResolution(r seam.HeartbeatResolution) bool {
	switch r {
	case seam.HeartbeatResolutionCompleted, seam.HeartbeatResolutionHeld, seam.HeartbeatResolutionFailed, seam.HeartbeatResolutionCancelled, seam.HeartbeatResolutionUncertain, seam.HeartbeatResolutionOperatorReleased:
		return true
	}
	return false
}

func (s *Store) ResolveOccurrenceTx(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatOccurrenceResolution) (out seam.HeartbeatOccurrence, replayed bool, err error) {
	if err = s.validTx(tx); err != nil {
		return out, false, err
	}
	if !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.OccurrenceID) || !validID(cmd.ReferenceID) || !validResolution(cmd.Resolution) {
		return out, false, errors.New("heartbeat: occurrence resolution is invalid")
	}
	if len(cmd.HoldReason) > maxCauseBytes {
		return out, false, errors.New("heartbeat: occurrence cause exceeds its bound")
	}
	digestValue, _, err := digest(scopeResolve, cmd)
	if err != nil {
		return out, false, err
	}
	if raw, ok, e := commandRead(ctx, tx, string(principal), scopeResolve, string(cmd.CommandID), digestValue); e != nil {
		return out, false, e
	} else if ok {
		err = json.Unmarshal([]byte(raw), &out)
		return out, true, err
	}
	out, err = readOccurrence(ctx, tx, string(principal), string(cmd.OccurrenceID))
	if err != nil {
		return out, false, err
	}
	if out.Resolution != "" {
		if out.ResolutionRevision != cmd.ExpectedResolutionRevision {
			return out, false, errors.New("heartbeat: occurrence resolution revision conflict")
		}
	}
	if out.ResolutionRevision != cmd.ExpectedResolutionRevision {
		return out, false, errors.New("heartbeat: occurrence resolution revision conflict")
	}
	if cmd.Resolution == seam.HeartbeatResolutionCompleted && (out.WakeOriginID == "" || (out.State != seam.HeartbeatOccurrenceEnrolled && out.Resolution != seam.HeartbeatResolutionFailed && out.Resolution != seam.HeartbeatResolutionCancelled && out.Resolution != seam.HeartbeatResolutionUncertain)) {
		return out, false, errors.New("heartbeat: completion requires an enrolled wake origin")
	}
	if cmd.Resolution == seam.HeartbeatResolutionOperatorReleased && out.State != seam.HeartbeatOccurrenceHeld && !(out.State == seam.HeartbeatOccurrenceEnrolled && (cmd.HoldReason == "wake_stopped" || cmd.HoldReason == "operator_terminal_release")) {
		return out, false, errors.New("heartbeat: operator release requires a held occurrence")
	}
	if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased && cmd.HoldReason == "" {
		return out, false, errors.New("heartbeat: held resolution requires a cause")
	}
	now := time.Now().UTC()
	state := out.State
	hold := out.HoldReason
	if cmd.Resolution != seam.HeartbeatResolutionCompleted {
		state = seam.HeartbeatOccurrenceHeld
		hold = cmd.HoldReason
	}
	nextResolutionRevision := out.ResolutionRevision + 1
	if _, err = tx.Exec(ctx, `INSERT INTO heartbeat_occurrence_resolutions(resolution_id,principal_id,occurrence_id,revision,command_id,resolution,reference_id,hold_reason,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, seam.NewOpaqueID(), principal, cmd.OccurrenceID, nextResolutionRevision, cmd.CommandID, cmd.Resolution, cmd.ReferenceID, hold, now.Format(time.RFC3339Nano)); err != nil {
		return out, false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE heartbeat_occurrences SET state=?,resolution=?,resolution_revision=?,resolution_reference_id=?,hold_reason=?,updated_at=? WHERE principal_id=? AND occurrence_id=? AND resolution_revision=?`, state, cmd.Resolution, nextResolutionRevision, cmd.ReferenceID, hold, now.Format(time.RFC3339Nano), principal, cmd.OccurrenceID, out.ResolutionRevision); err != nil {
		return out, false, err
	}
	out.State, out.Resolution, out.ResolutionRevision, out.ResolutionReferenceID, out.HoldReason, out.UpdatedAt = state, cmd.Resolution, nextResolutionRevision, cmd.ReferenceID, hold, now
	if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased {
		_, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET last_hold_reason=?,updated_at=? WHERE principal_id=? AND schedule_id=?`, hold, now.Format(time.RFC3339Nano), principal, out.ScheduleID)
		if err != nil {
			return out, false, err
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE heartbeat_schedules SET last_hold_reason='',updated_at=? WHERE principal_id=? AND schedule_id=?`, now.Format(time.RFC3339Nano), principal, out.ScheduleID)
		if err != nil {
			return out, false, err
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, false, err
	}
	if err = commandWrite(ctx, tx, string(principal), scopeResolve, string(cmd.CommandID), digestValue, string(raw)); err != nil {
		return out, false, err
	}
	return out, false, nil
}
