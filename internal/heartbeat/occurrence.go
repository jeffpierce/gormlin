package heartbeat

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AttachOccurrenceTx(_ context.Context, _ *ledger.WriteTx, principal, occurrenceID, wakeOriginID seam.OpaqueID) (out seam.HeartbeatOccurrence, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || !validID(occurrenceID) || !validID(wakeOriginID) {
		return out, errors.New("heartbeat: occurrence attachment is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(principal), string(occurrenceID))
	if err != nil {
		return out, err
	}
	if o.WakeOriginID != "" {
		if o.WakeOriginID != wakeOriginID || o.EnrollmentSequence != 0 {
			return copyOccurrence(o), errors.New("heartbeat: occurrence attachment conflict")
		}
		return copyOccurrence(o), nil
	}
	if o.State == seam.HeartbeatOccurrenceHeld {
		return copyOccurrence(o), errors.New("heartbeat: held occurrence requires explicit resolution")
	}
	o.State, o.WakeOriginID, o.EnrollmentSequence, o.UpdatedAt = seam.HeartbeatOccurrenceEnrolled, wakeOriginID, 0, time.Now().UTC()
	if schedule, ok := s.schedules[string(o.ScheduleID)]; ok {
		schedule.LastWakeOriginID, schedule.LastEnrollmentSequence, schedule.UpdatedAt = wakeOriginID, 0, o.UpdatedAt
	}
	s.log.Info("heartbeat.occurrence_enrolled", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", wakeOriginID)
	return copyOccurrence(o), nil
}

func validResolution(r seam.HeartbeatResolution) bool {
	switch r {
	case seam.HeartbeatResolutionCompleted, seam.HeartbeatResolutionHeld, seam.HeartbeatResolutionFailed, seam.HeartbeatResolutionCancelled, seam.HeartbeatResolutionUncertain, seam.HeartbeatResolutionOperatorReleased:
		return true
	}
	return false
}

func (s *Store) ResolveOccurrenceTx(_ context.Context, _ *ledger.WriteTx, principal seam.OpaqueID, cmd seam.HeartbeatOccurrenceResolution) (out seam.HeartbeatOccurrence, replayed bool, err error) {
	if err = s.valid(); err != nil {
		return out, false, err
	}
	if !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.OccurrenceID) || !validID(cmd.ReferenceID) || !validResolution(cmd.Resolution) {
		return out, false, errors.New("heartbeat: occurrence resolution is invalid")
	}
	if len(cmd.HoldReason) > maxCauseBytes {
		return out, false, errors.New("heartbeat: occurrence cause exceeds its bound")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(principal), string(cmd.OccurrenceID))
	if err != nil {
		return out, false, err
	}
	if o.ResolutionRevision != cmd.ExpectedResolutionRevision {
		return copyOccurrence(o), false, errors.New("heartbeat: occurrence resolution revision conflict")
	}
	if cmd.Resolution == seam.HeartbeatResolutionCompleted && (o.WakeOriginID == "" || (o.State != seam.HeartbeatOccurrenceEnrolled && o.Resolution != seam.HeartbeatResolutionFailed && o.Resolution != seam.HeartbeatResolutionCancelled && o.Resolution != seam.HeartbeatResolutionUncertain)) {
		return copyOccurrence(o), false, errors.New("heartbeat: completion requires an enrolled wake origin")
	}
	if cmd.Resolution == seam.HeartbeatResolutionOperatorReleased && o.State != seam.HeartbeatOccurrenceHeld && !(o.State == seam.HeartbeatOccurrenceEnrolled && (cmd.HoldReason == "wake_stopped" || cmd.HoldReason == "operator_terminal_release")) {
		return copyOccurrence(o), false, errors.New("heartbeat: operator release requires a held occurrence")
	}
	if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased && cmd.HoldReason == "" {
		return copyOccurrence(o), false, errors.New("heartbeat: held resolution requires a cause")
	}
	now := time.Now().UTC()
	state, hold := o.State, o.HoldReason
	if cmd.Resolution != seam.HeartbeatResolutionCompleted {
		state, hold = seam.HeartbeatOccurrenceHeld, cmd.HoldReason
	}
	next := o.ResolutionRevision + 1
	o.ResolutionHistory = append(o.ResolutionHistory, seam.HeartbeatResolutionEvent{Revision: next, CommandID: cmd.CommandID, Resolution: cmd.Resolution, ReferenceID: cmd.ReferenceID, HoldReason: hold, CreatedAt: now})
	if len(o.ResolutionHistory) > maxHistory {
		o.ResolutionHistory = o.ResolutionHistory[len(o.ResolutionHistory)-maxHistory:]
	}
	o.State, o.Resolution, o.ResolutionRevision, o.ResolutionReferenceID, o.HoldReason, o.UpdatedAt = state, cmd.Resolution, next, cmd.ReferenceID, hold, now
	if schedule, ok := s.schedules[string(o.ScheduleID)]; ok {
		schedule.UpdatedAt = now
		schedule.LastHoldReason = ""
		if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased {
			schedule.LastHoldReason = hold
		}
	}
	s.log.Info("heartbeat.occurrence_resolved", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "resolution", string(cmd.Resolution), "resolution_revision", next, "cause", hold, "command_id", cmd.CommandID)
	return copyOccurrence(o), false, nil
}
