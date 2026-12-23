package heartbeat

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AttachOccurrence(_ context.Context, principal, occurrenceID, wakeOriginID seam.OpaqueID) (out seam.HeartbeatOccurrence, err error) {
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
		if s.savePending {
			return copyOccurrence(o), s.persistLocked()
		}
		return copyOccurrence(o), nil
	}
	if o.State == seam.HeartbeatOccurrenceHeld {
		return copyOccurrence(o), errors.New("heartbeat: held occurrence requires explicit resolution")
	}
	o.State, o.WakeOriginID, o.EnrollmentSequence, o.HoldReason, o.UpdatedAt = seam.HeartbeatOccurrenceEnrolled, wakeOriginID, 0, "", time.Now().UTC()
	if schedule, ok := s.schedules[string(o.ScheduleID)]; ok && schedule.LastOccurrenceID == o.OccurrenceID {
		schedule.LastWakeOriginID, schedule.LastEnrollmentSequence, schedule.UpdatedAt = wakeOriginID, 0, o.UpdatedAt
		if err = s.persistLocked(); err != nil {
			// Admission is already live. Never erase its only ownership link.
			return copyOccurrence(o), err
		}
	}
	s.log.Info("heartbeat.occurrence_enrolled", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", wakeOriginID)
	return copyOccurrence(o), nil
}

func validResolution(r seam.HeartbeatResolution) bool {
	switch r {
	case seam.HeartbeatResolutionCompleted, seam.HeartbeatResolutionHeld, seam.HeartbeatResolutionFailed, seam.HeartbeatResolutionCancelled, seam.HeartbeatResolutionInterrupted, seam.HeartbeatResolutionOperatorReleased:
		return true
	}
	return false
}

func (s *Store) ResolveOccurrence(_ context.Context, principal seam.OpaqueID, cmd seam.HeartbeatOccurrenceResolution) (out seam.HeartbeatOccurrence, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || !validID(cmd.CommandID) || !validID(cmd.OccurrenceID) || !validID(cmd.ReferenceID) || !validResolution(cmd.Resolution) {
		return out, errors.New("heartbeat: occurrence resolution is invalid")
	}
	if len(cmd.HoldReason) > maxCauseBytes {
		return out, errors.New("heartbeat: occurrence cause exceeds its bound")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(principal), string(cmd.OccurrenceID))
	if err != nil {
		return out, err
	}
	if cmd.Resolution == seam.HeartbeatResolutionCompleted && (o.WakeOriginID == "" || (o.State != seam.HeartbeatOccurrenceEnrolled && o.Resolution != seam.HeartbeatResolutionFailed && o.Resolution != seam.HeartbeatResolutionCancelled && o.Resolution != seam.HeartbeatResolutionInterrupted)) {
		return copyOccurrence(o), errors.New("heartbeat: completion requires an enrolled wake origin")
	}
	if cmd.Resolution == seam.HeartbeatResolutionOperatorReleased && o.State != seam.HeartbeatOccurrenceHeld && !(o.State == seam.HeartbeatOccurrenceEnrolled && (cmd.HoldReason == "wake_stopped" || cmd.HoldReason == "operator_terminal_release")) {
		return copyOccurrence(o), errors.New("heartbeat: operator release requires a held occurrence")
	}
	if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased && cmd.HoldReason == "" {
		return copyOccurrence(o), errors.New("heartbeat: held resolution requires a cause")
	}
	previous := *o
	now, ended := time.Now().UTC(), RunEnded(*o)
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
	// An older run changes its schedule only when it is the bad run shown there.
	if schedule, ok := s.schedules[string(o.ScheduleID)]; ok && (schedule.LastOccurrenceID == o.OccurrenceID || namesBadRun(schedule, o)) {
		before := *schedule
		schedule.UpdatedAt = now
		if schedule.LastOccurrenceID == o.OccurrenceID {
			schedule.LastHoldReason, schedule.LastResolution = "", cmd.Resolution
			if cmd.Resolution != seam.HeartbeatResolutionCompleted && cmd.Resolution != seam.HeartbeatResolutionOperatorReleased {
				schedule.LastHoldReason = hold
			}
		}
		s.noteEndLocked(schedule, o)
		if persistErr := s.persistLocked(); persistErr != nil {
			if cmd.Resolution == seam.HeartbeatResolutionOperatorReleased {
				*o, *schedule = previous, before
				s.log.Warn("heartbeat.release_not_saved", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "cause", persistErr.Error(), "effect", "release rolled back; retry release")
				return copyOccurrence(o), persistErr
			}
			// The resolution holds in this process; the saved record is behind
			// and the next write catches it up.
			s.log.Warn("heartbeat.last_resolution_not_saved", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "cause", persistErr.Error(), "effect", "saved schedule record is behind until the next write")
		}
	}
	s.log.Info("heartbeat.occurrence_resolved", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", o.WakeOriginID, "receipt_id", cmd.ReferenceID, "resolution", string(cmd.Resolution), "resolution_revision", next, "cause", hold, "command_id", cmd.CommandID)
	if !ended {
		s.warnBadEnd(*o)
	}
	return copyOccurrence(o), nil
}
