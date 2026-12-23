package heartbeat

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestartHoldReason is the hold on an occurrence that an earlier process had
// queued, that had no resolution when that process ended and that is no longer
// in the inbox. It may have partly run, so it ends as interrupted; the
// schedule's next due run still starts.
const RestartHoldReason = "process_restart_before_run"

// rebuildLast restores the schedule's last occurrence from the fields saved
// with the schedule (last occurrence, due sequence, wake origin, hold reason,
// resolution), so reads of it and the hold it left survive a restart. An
// occurrence claimed but never queued stays pending, so this process goes on
// queueing it in the time it has left. One that was queued stays open as well:
// only the inbox knows whether it can still run, and the scheduler asks it
// (runtime_reconcile.go). Historical fields remain empty for legacy settings
// without a claim snapshot, whose unresolved occurrence is always marked held
// and interrupted with RestartHoldReason; the schedule shows that reason too.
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
	if s.restored == nil {
		s.restored = make(map[string]bool)
	}
	s.restored[string(o.OccurrenceID)] = true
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
	case o.WakeOriginID == "" && claim.OccurrenceID != "":
		o.State = seam.HeartbeatOccurrencePending
		if claim.Paused || !saved.Enabled {
			o.HoldReason = PausedBeforeQueue
		}
		// This process queues it, so its wake will be this process's own.
		delete(s.restored, string(o.OccurrenceID))
	case claim.OccurrenceID != "":
		o.State = seam.HeartbeatOccurrenceEnrolled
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
