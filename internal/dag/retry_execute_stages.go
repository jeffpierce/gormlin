package dag

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) checkpointQueuedGit(ctx context.Context, e *queuedExecution, path, branch, start string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.admissionMutate(ctx, e.key.RunID, func(r *runDoc) error {
		if s.queuedEnrollmentFenced(e) {
			return admissionBusy("Stop or Cancel is being recorded for the queued Retry.")
		}
		if _, err := s.checkQueuedExecutionSource(e, r); err != nil {
			return err
		}
		q := r.task(e.key.TaskID).QueuedRetry
		q.GitStarted = true
		q.WorktreePath, q.WorktreeBranch, q.WorktreeStart = path, branch, start
		e.appendLog(r, "retry_worktree_preparing", "", "")
		r.touch()
		return nil
	})
	if err == nil {
		e.queued.GitStarted = true
		e.queued.WorktreePath, e.queued.WorktreeBranch, e.queued.WorktreeStart = path, branch, start
		e.log(ctx, s, "worktree_preparing", "")
	}
	return err
}

func (s *Store) cleanupQueuedWorktree(ctx context.Context, e *queuedExecution, action *preparedAdmissionAction, run *runDoc, wt *worktreeDoc, cause error) error {
	if err := s.discardWorktree(ctx, run, wt, cause); err != nil {
		action.handoffComplete() // The queue checkpoint owns the uncertain Git effect.
		return errors.Join(cause, err)
	}
	e.gitCleaned = true
	action.handoffComplete()
	return cause
}

func (s *Store) recheckQueuedSourceChild(ctx context.Context, e *queuedExecution) error {
	live, err := s.invocationActive(ctx, e.source.WorkOriginID)
	if err != nil {
		return err
	}
	if live {
		return retrySourceLive()
	}
	return s.checkQueuedRetryChild(e.source.WorkOriginID)
}

func (s *Store) qualifyQueuedReservation(r *runDoc, e *queuedExecution) error {
	if _, err := s.checkQueuedExecutionSource(e, r); err != nil {
		return err
	}
	if s.queuedEnrollmentFenced(e) {
		return admissionBusy("Stop or Cancel is being recorded for the queued Retry.")
	}
	return nil
}

func (s *Store) failQueuedReservation(ctx context.Context, e *queuedExecution, action *preparedAdmissionAction, run *runDoc, wt *worktreeDoc, cause error) error {
	defer action.handoffComplete() // The exact queue or reservation now owns recovery.
	e.gitCleaned = s.failedReservationWorktree(ctx, run, e.key.TaskID, e.queued.AttemptID, wt, cause)
	if !taskAdmissionBusy(cause) || !e.queued.GitStarted {
		return cause
	}
	if !e.gitCleaned {
		return held(reasonRetryGitUnconfirmed, "Stop or Cancel interrupted preparation, and worktree cleanup is unconfirmed.")
	}
	err := s.admissionMutate(ctx, e.key.RunID, func(r *runDoc) error {
		t := r.task(e.key.TaskID)
		if t == nil || t.QueuedRetry == nil || *t.QueuedRetry != e.queued {
			return errNoChange
		}
		t.QueuedRetry.GitStarted = false
		t.QueuedRetry.WorktreePath, t.QueuedRetry.WorktreeBranch, t.QueuedRetry.WorktreeStart = "", "", ""
		e.appendLog(r, "retry_worktree_discarded", "stop_or_cancel", "")
		r.touch()
		return nil
	})
	return errors.Join(cause, err)
}

func recordQueuedReservation(r *runDoc, t *taskDoc, a *attemptDoc, e *queuedExecution) {
	t.QueuedRetry = nil
	a.QueuedRetryCommandID = e.key.CommandID
	e.appendLog(r, "retry_queue_reserved", string(e.queued.SourceAttemptID), "")
	note := "accepted queued Retry"
	if e.grant.direct != "" {
		note = directRetryNote(e.grant.direct, e.queued.SourceAttemptID)
		e.appendLog(r, "retry_acknowledged", "by "+rulerLabel(e.queued.By.Actor)+": "+note, "")
	}
	a.Operator = ruling(seam.DAGTaskCommand{Action: seam.DAGActionRetry}, e.queued.By, note)
}

func (e *queuedExecution) appendLog(r *runDoc, event, reason string, outcome seam.Outcome) {
	row := r.appendLog(event, string(e.key.TaskID), string(e.queued.AttemptID), reason, outcome)
	row.CommandID, row.ReceiptID = string(e.key.CommandID), string(seam.NewOpaqueID())
}

func (s *Store) enterQueuedChild(ctx context.Context, e *queuedExecution) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.admissionMutate(ctx, e.key.RunID, func(r *runDoc) error {
		if s.queuedEnrollmentFenced(e) {
			return queuedEnrollmentStopped()
		}
		a, err := e.reservation(r)
		if err != nil {
			return err
		}
		a.RetryChildEntered = true
		e.appendLog(r, "retry_child_preparing", "", "")
		r.touch()
		return nil
	})
	if err == nil {
		e.log(ctx, s, "child_preparing", "")
	}
	return err
}

func (e *queuedExecution) reservation(r *runDoc) (*attemptDoc, error) {
	t, a := r.attempt(e.queued.AttemptID)
	if r.StopRequested || t == nil || t.ID != e.key.TaskID || t.Current != e.queued.AttemptID ||
		a.CancelRequested || a.QueuedRetryCommandID != e.key.CommandID ||
		a.AdmissionPending == nil || a.AdmissionPending.CommandID != e.queued.ChildCommandID {
		return nil, queuedEnrollmentStopped()
	}
	return a, nil
}

// The per-run writer orders final publication against the saved Stop and
// Cancel. Child creation, Git and producer/config validation run outside it.
// The owned conversation publication defers observers to the outer scope.
func (s *Store) activateQueuedChild(ctx context.Context, e *queuedExecution, publish func() error) error {
	lock := s.runLock(e.key.RunID)
	if err := lockAdmission(ctx, lock); err != nil {
		return err
	}
	defer lock.Unlock()
	if s.queuedEnrollmentFenced(e) {
		return queuedEnrollmentStopped()
	}
	run, _, err := s.exactRun(e.key.RunID)
	if err != nil {
		return err
	}
	a, err := e.reservation(run)
	if err != nil {
		return err
	}
	if a.Admission == nil || a.WorkOriginID == "" || a.Admission.CommandID != e.queued.ChildCommandID {
		return held("retry_child_unconfirmed", "The exact child must be retained before executable enrollment.")
	}
	return publish()
}

func queuedEnrollmentStopped() error {
	return held("admission_stopped", "The retained Retry was stopped before executable enrollment.")
}

type queuedStopKey struct {
	run, attempt seam.OpaqueID
}

// Fence publication during act-first delivery. The caller owns runLock and
// RecordStop releases the fence after its write. StopTargets is a pure read.
func (s *Store) fenceQueuedEnrollment(runID, attemptID seam.OpaqueID) func() {
	key := queuedStopKey{runID, attemptID}
	value, _ := s.retryStops.LoadOrStore(key, new(int))
	n := value.(*int)
	(*n)++
	return sync.OnceFunc(func() {
		lock := s.runLock(runID)
		lock.Lock()
		defer lock.Unlock()
		(*n)--
		if *n == 0 {
			s.retryStops.Delete(key)
		}
	})
}

func (s *Store) queuedEnrollmentFenced(e *queuedExecution) bool {
	_, stop := s.retryStops.Load(queuedStopKey{run: e.key.RunID})
	_, cancel := s.retryStops.Load(queuedStopKey{run: e.key.RunID, attempt: e.queued.AttemptID})
	return stop || cancel
}
