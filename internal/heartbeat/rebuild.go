package heartbeat

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestartHoldReason is the hold on an occurrence that was claimed (and perhaps
// queued) by an earlier process and had no resolution when that process ended.
// Its queued wake lived in that process's inbox, so the fire did not run unless
// the destination transcript says otherwise.
const RestartHoldReason = "process_restart_before_run"

// rebuildLast restores the schedule's last occurrence from the fields saved
// with the schedule (last occurrence, due sequence, wake origin, hold reason,
// resolution), so reads of it and the hold it left survive a restart. An
// occurrence that was unresolved is marked held and interrupted with
// RestartHoldReason; the schedule shows that reason too. Historical fields
// remain empty for legacy settings without a claim snapshot.
func (s *Store) rebuildLast(saved *seam.HeartbeatSchedule) (bool, bool) {
	return s.rebuildLastSnapshot(saved, claimSnapshot{})
}

func (s *Store) rebuildLastSnapshot(saved *seam.HeartbeatSchedule, claim claimSnapshot) (rebuilt, interrupted bool) {
	if saved.LastOccurrenceID == "" {
		return false, false
	}
	o := seam.HeartbeatOccurrence{SchemaVersion: seam.HeartbeatOccurrenceSchema, OccurrenceID: saved.LastOccurrenceID, PrincipalID: saved.PrincipalID,
		ScheduleID: saved.ScheduleID, DueSequence: saved.LastDueSequence,
		WakeOriginID: saved.LastWakeOriginID, EnrollmentSequence: saved.LastEnrollmentSequence, HoldReason: saved.LastHoldReason,
		UpdatedAt: saved.UpdatedAt}
	if s.rebuilt == nil {
		s.rebuilt = make(map[string]bool)
	}
	s.rebuilt[string(o.OccurrenceID)] = claim.OccurrenceID != ""
	claim.apply(&o)
	switch {
	case saved.LastResolution != "":
		o.Resolution, o.ResolutionRevision = saved.LastResolution, 1
		o.State = seam.HeartbeatOccurrenceHeld
		if saved.LastResolution == seam.HeartbeatResolutionCompleted && o.WakeOriginID != "" {
			o.State = seam.HeartbeatOccurrenceEnrolled
		}
	case saved.LastHoldReason != "":
		o.State = seam.HeartbeatOccurrenceHeld
	default:
		now := time.Now().UTC()
		o.State, o.Resolution, o.ResolutionRevision, o.HoldReason, o.UpdatedAt = seam.HeartbeatOccurrenceHeld, seam.HeartbeatResolutionInterrupted, 1, RestartHoldReason, now
		o.ResolutionHistory = []seam.HeartbeatResolutionEvent{{Revision: 1, CommandID: stableID("restart", saved.ScheduleID, 0, saved.LastDueSequence),
			Resolution: seam.HeartbeatResolutionInterrupted, ReferenceID: o.OccurrenceID, HoldReason: RestartHoldReason, CreatedAt: now}}
		saved.LastHoldReason, saved.LastResolution = RestartHoldReason, seam.HeartbeatResolutionInterrupted
		interrupted = true
	}
	s.occurrences[string(o.OccurrenceID)] = &o
	return true, interrupted
}
