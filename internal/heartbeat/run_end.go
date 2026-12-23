package heartbeat

import (
	"context"
	"errors"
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

func namesBadRun(schedule *seam.HeartbeatSchedule, o *seam.HeartbeatOccurrence) bool {
	return schedule.BadRun != nil && schedule.BadRun.OccurrenceID == o.OccurrenceID
}

// noteEndLocked keeps the schedule's bad run: a bad end starts the streak or
// becomes its latest run, a completed run ends it, and so does the operator's
// release of the named run or the schedule's latest run. Cancellation alone
// leaves the alert unchanged.
func (s *Store) noteEndLocked(schedule *seam.HeartbeatSchedule, o *seam.HeartbeatOccurrence) {
	resolution, bad := badEnd(*o)
	switch {
	case bad:
		run := seam.HeartbeatBadRun{FirstOccurrenceID: o.OccurrenceID, Since: o.UpdatedAt, OccurrenceID: o.OccurrenceID, Resolution: resolution, Reason: o.HoldReason}
		if prior := schedule.BadRun; prior != nil {
			run.FirstOccurrenceID, run.Since = prior.FirstOccurrenceID, prior.Since
		}
		schedule.BadRun = &run
	case schedule.BadRun == nil:
		return
	case o.Resolution == seam.HeartbeatResolutionCompleted, o.Resolution == seam.HeartbeatResolutionOperatorReleased && (namesBadRun(schedule, o) || schedule.LastOccurrenceID == o.OccurrenceID):
		if !namesBadRun(schedule, o) && o.Resolution == seam.HeartbeatResolutionOperatorReleased {
			s.log.Info("heartbeat.prior_alert_cleared", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "bad_occurrence_id", schedule.BadRun.OccurrenceID, "cause", "latest_run_released")
		}
		schedule.BadRun = nil
	default:
		return
	}
	s.alertsMoved = true
}

// warnBadEnd is the one warning for a run that ended badly.
func (s *Store) warnBadEnd(o seam.HeartbeatOccurrence) {
	if resolution, bad := badEnd(o); bad {
		s.log.Warn("heartbeat.run_ended_badly", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "resolution", string(resolution),
			"cause", o.HoldReason, "effect", "this run is over and does not block the schedule's next due run; the operator has one alert for it until a run completes")
	}
}

// NoteQueueFailure keeps, in this process, why the last try to queue a pending
// run failed, so its end can name the last cause. It is not saved: a save wakes
// the scheduler, which would try again before its backoff.
func (s *Store) NoteQueueFailure(principal, occurrenceID seam.OpaqueID, cause string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(principal), string(occurrenceID))
	if err != nil {
		return err
	}
	if o.State != seam.HeartbeatOccurrencePending {
		return errors.New("heartbeat: occurrence is not waiting to be queued")
	}
	o.HoldReason = cause
	return nil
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
