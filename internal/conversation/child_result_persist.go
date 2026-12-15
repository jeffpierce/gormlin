package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A captured result lives in memory the moment it is captured, and in the
// child's job file once a write of that file succeeds. When the write fails the
// result stays in memory, publication waits for a successful save, and the same record
// is written again here. The result id is the dedupe key: a retry that finds the
// id already in the file (the failed write landed after all) writes nothing, so
// the file never holds a second record of one result.
var childResultPersistDelays = []time.Duration{250 * time.Millisecond, time.Second, 3 * time.Second, 10 * time.Second, 30 * time.Second}

// childResultPersisting holds the result ids with a retry already running.
var childResultPersisting sync.Map

var errChildJobChangedDuringRecord = errors.New("the child job changed while the result was being recorded")

// Only a missing assignment on the initial read leaves nothing to close.
// A missing temporary file during replacement is a failed write.
var errChildAssignmentMissing = errors.New("child assignment missing")

// errChildJobArchived is final for a record: an archived child job takes no
// new records, so trying again cannot help.
var errChildJobArchived = errors.New("the child job was archived without this result, and an archived job takes no new records")

// persistChildResult writes obs into the child's job file unless the file
// already holds it. The state change that goes with the result is applied by
// captureNextJob. written is false when nothing needed writing.
func (s *Store) persistChildResult(ctx context.Context, obs seam.ChildResultObservation) (written bool, err error) {
	invocationLive := workInvocationPresent(obs.ChildWorkOriginID) // before childJobMu, as in captureResultInJob
	childJobMu.Lock()
	defer childJobMu.Unlock()
	job, archived, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if jobfiles.IsMissing(err) {
		return false, fmt.Errorf("%w: %w", errChildAssignmentMissing, err)
	}
	if err != nil {
		return false, err
	}
	if archived {
		// An archived child takes no new records. It holds this result only
		// if a write landed before the archive: that is verified retention,
		// with nothing to write; otherwise the caller says what that leaves.
		_, _, found, err := captureSettlementEvidence(job, obs)
		if err != nil {
			return false, err
		}
		if found {
			return false, nil
		}
		return false, errChildJobArchived
	}
	rec, latest, found, err := captureSettlementEvidence(job, obs)
	if err != nil || found {
		return false, err
	}
	next, _, err := captureNextJob(job, rec, latest, obs, invocationLive)
	if err != nil {
		return false, err
	}
	matched, err := s.homes.Jobs.ReplaceActiveIfUnchanged(ctx, job, next)
	if err != nil {
		return false, err
	}
	if !matched {
		return false, errChildJobChangedDuringRecord
	}
	return true, nil
}

// persistChildResultLater retries persistChildResult off the caller's path,
// at most one retry loop per result id.
func (s *Store) persistChildResultLater(obs seam.ChildResultObservation) {
	s.recordLater("result", obs.ResultID, obs.ChildWorkOriginID, func(ctx context.Context) (bool, error) {
		return s.persistChildResult(ctx, obs)
	})
}

// recordLater runs write until it succeeds, at most one loop per (what, id).
// Every failed attempt is a WARN with its cause; giving up is an ERROR. The
// loop is background work of the homes it writes to: when they close, it makes
// one last attempt at once and ends, and the close waits for it, so no write
// holds the jobs store open or lands after it closed.
func (s *Store) recordLater(what string, id, origin seam.OpaqueID, write func(context.Context) (bool, error)) {
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return
	}
	key := what + "\x00" + string(id)
	if _, running := childResultPersisting.LoadOrStore(key, struct{}{}); running {
		return
	}
	abandon := func(cause error, effect string) {
		s.log.Error("conversation.child."+what+"_record_abandoned", "module", "conversation", "result_id", safeLogID(id),
			"child_origin_id", safeLogID(origin), "cause", cause.Error(), "effect", effect)
	}
	delays := childResultPersistDelays
	label := fmt.Sprintf("child %s record (result_id=%s, child_origin_id=%s): not yet in the child job file, lost if the process ends now",
		what, safeLogID(id), safeLogID(origin))
	started := s.homes.Go(label, func(stop <-chan struct{}) {
		defer childResultPersisting.Delete(key)
		var last error
		for attempt, delay := range delays {
			closing := !waitOrStop(delay, stop)
			written, err := write(context.Background())
			if err == nil {
				s.log.Info("conversation.child."+what+"_recorded", "module", "conversation", "result_id", safeLogID(id),
					"child_origin_id", safeLogID(origin), "attempt", attempt+1, "written", written,
					"effect", "the child job file now holds it")
				return
			}
			last = err
			if errors.Is(err, errChildJobArchived) {
				abandon(err, "it is in memory and in use; the archived child job file does not hold it, so it is lost if the app restarts")
				return
			}
			if closing {
				abandon(err, "the data root closed before the write succeeded; the child job file does not hold it, so it is lost when this process ends")
				return
			}
			s.log.Warn("conversation.child."+what+"_record_retry", "module", "conversation", "result_id", safeLogID(id),
				"child_origin_id", safeLogID(origin), "attempt", attempt+1, "cause", err.Error())
		}
		abandon(last, "it is in memory and in use; the child job file does not hold it, so it is lost if the app restarts before another write of this job")
	})
	if !started {
		childResultPersisting.Delete(key)
		abandon(errDataRootClosing, "no retry runs once the data root is closing; the child job file does not hold it, so it is lost when this process ends")
	}
}

var errDataRootClosing = errors.New("the data root is closing")

// waitOrStop waits d, or until stop closes; it reports whether d passed.
func waitOrStop(d time.Duration, stop <-chan struct{}) bool {
	select {
	case <-stop:
		return false
	default:
	}
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-stop:
		return false
	}
}

// keepChildResultRetained is the foreground form for a caller that is about to
// rely on the job file holding obs: one attempt now, and on failure a WARN and
// the background retry. Publication needs the saved result before activation.
func (s *Store) keepChildResultRetained(ctx context.Context, obs seam.ChildResultObservation) error {
	if _, err := s.persistChildResult(ctx, obs); err != nil {
		if errors.Is(err, errChildJobArchived) {
			// An archived child takes no new records; the result stays in memory.
			s.log.Info("conversation.child.result_record_skipped", "module", "conversation", "result_id", safeLogID(obs.ResultID),
				"child_origin_id", safeLogID(obs.ChildWorkOriginID), "effect", "the child job is archived; the result stays in memory only")
			return err
		}
		s.log.Warn("conversation.child.result_record_failed", "module", "conversation", "result_id", safeLogID(obs.ResultID),
			"child_origin_id", safeLogID(obs.ChildWorkOriginID), "cause", err.Error(),
			"effect", "publication stopped; the job file write is retried in the background")
		s.persistChildResultLater(obs)
		return err
	}
	return nil
}
