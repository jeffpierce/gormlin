package heartbeat

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunEnded is the one rule for whether a run is over. A run can still run while
// it is claimed and waits to be queued (pending), or is queued or running
// (enrolled) with no resolution; one parked on a permission question or a
// ceiling is still running, since its result is not written yet. Every
// resolution ends it, and so does a claim that was held at once.
func RunEnded(o seam.HeartbeatOccurrence) bool {
	return o.Resolution != "" || o.State == seam.HeartbeatOccurrenceHeld
}

// badEnd says how a run ended when it ended as failed, interrupted or held.
func badEnd(o seam.HeartbeatOccurrence) (seam.HeartbeatResolution, bool) {
	switch o.Resolution {
	case seam.HeartbeatResolutionFailed, seam.HeartbeatResolutionInterrupted, seam.HeartbeatResolutionHeld:
		return o.Resolution, true
	case "":
		return seam.HeartbeatResolutionHeld, o.State == seam.HeartbeatOccurrenceHeld
	}
	return "", false
}

// noteEndLocked keeps the schedule's bad run: a bad end becomes it, and a
// completed run or the operator's release of a run clears it. Cancellation
// alone leaves it unchanged.
func (s *Store) noteEndLocked(schedule *seam.HeartbeatSchedule, o *seam.HeartbeatOccurrence) {
	resolution, bad := badEnd(*o)
	switch {
	case bad:
		schedule.BadRun = &seam.HeartbeatBadRun{Since: o.UpdatedAt, OccurrenceID: o.OccurrenceID, Resolution: resolution, Reason: o.HoldReason}
	case schedule.BadRun != nil && (o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased):
		schedule.BadRun = nil
	default:
		return
	}
	s.alertsMoved = true
}

// NoteQueueFailure keeps, in this process, why the last try to queue a pending
// run failed, so its end can name the last cause. It is not saved: a save wakes
// the scheduler, which would try again before its backoff.
func (s *Store) NoteQueueFailure(occurrenceID seam.OpaqueID, cause string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.occurrences[string(occurrenceID)]; o != nil {
		o.HoldReason = cause
	}
}

// BadRuns is every schedule of the principal whose last bad run no later run
// has made good.
func (s *Store) BadRuns(_ context.Context, principal seam.OpaqueID) ([]seam.HeartbeatSchedule, error) {
	if err := s.valid(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	var out []seam.HeartbeatSchedule
	for _, item := range s.schedules {
		if item.PrincipalID == principal && item.BadRun != nil {
			out = append(out, s.scheduleView(item))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ScheduleID < out[j].ScheduleID })
	return out, nil
}
