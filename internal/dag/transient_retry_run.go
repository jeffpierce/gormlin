package dag

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type dueWait struct {
	task, attempt seam.OpaqueID
	cause         string
	waited        time.Duration
}

// RetryTransientWaits starts the automatic retry of up to limit tasks of the
// run whose wait is over. It is the same path as the person's Retry
// (retryAttempt), marked as the host's so it never reopens a stopped run. A
// refused start is not an error of the run: the task waits its next step and
// the other tasks go on. more reports that due tasks were left for the next
// pass.
func (s *Store) RetryTransientWaits(ctx context.Context, runID seam.OpaqueID, limit int) (started int, more bool, err error) {
	var due []dueWait
	now := transientClock()
	if err = s.read(runID, func(r *runDoc) error {
		if r.StopRequested {
			return nil
		}
		for _, t := range r.Tasks {
			if t.waitingToRetry() && !parseTime(t.Retry.NextAt).After(now) {
				due = append(due, dueWait{task: t.ID, attempt: t.Retry.AttemptID, cause: t.Retry.Cause, waited: time.Duration(t.Retry.WaitedMS) * time.Millisecond})
			}
		}
		return nil
	}); err != nil || len(due) == 0 {
		return 0, false, err
	}
	for _, w := range due {
		if started >= limit {
			return started, true, nil
		}
		if ctx.Err() != nil {
			return started, false, ctx.Err()
		}
		cmd := seam.DAGTaskCommand{CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry, RunID: runID, TaskID: w.task, ExpectedAttemptID: w.attempt,
			Reason: "automatic retry after a transient provider failure: " + w.cause}
		out, retryErr := s.retryAttempt(withAutoRetry(ctx), cmd)
		switch {
		case retryErr == nil:
			started++
			s.log.Info("DAG transient retry started", "module", "dag", "run_id", runID, "task_id", w.task, "source_attempt_id", w.attempt, "attempt_id", out.AttemptID,
				"cause", w.cause, "waited", w.waited.Round(time.Second).String(), "effect", "a fresh attempt on the task's own route and model")
		case taskAdmissionBusy(retryErr):
			s.armTransientRetry(runID, w.attempt, transientClock().Add(2*time.Second))
		case transientStartUnsettled(ctx, retryErr) != nil:
			return started, false, transientStartUnsettled(ctx, retryErr)
		default:
			if err = s.transientStartRefused(ctx, runID, w, retryErr); err != nil {
				return started, false, err
			}
		}
	}
	return started, false, nil
}

// transientStartUnsettled is the error a failed automatic start hands back to
// the caller instead of being treated as a refusal: the closed context, or a
// retry whose save may have changed the run. Moving that task to its next
// wait would write over a change nobody can see, so the caller holds the run
// with this cause. Nil for an ordinary refusal.
func transientStartUnsettled(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if priorRunWriteUnconfirmed(err) {
		return err
	}
	return nil
}

// transientStartRefused moves a task whose automatic start was refused to its
// next wait, or fails it with its cause once the budget is spent. A task the
// person already acted on is left alone. A save of that move that failed, or
// whose result could not be confirmed, is handed back: the caller holds the
// run with it as the cause (the pass reports it once, and counts an
// unconfirmed save as one), and the held run is passed again after its backoff.
func (s *Store) transientStartRefused(ctx context.Context, runID seam.OpaqueID, w dueWait, refusal error) error {
	why := diagnosticCause(refusal)
	noticeCtx, notices := beginAdmissionNotices(ctx)
	defer finishStandaloneNotices(notices)
	log := s.admissionLogger(noticeCtx)
	waiting := false
	err := s.mutate(runID, func(r *runDoc) error {
		t, a := r.attempt(w.attempt)
		if t == nil || !t.waitingToRetry() || t.Retry.AttemptID != w.attempt || t.Current != w.attempt {
			return errNoChange
		}
		log.Info("DAG transient retry not started", "module", "dag", "run_id", runID, "task_id", t.ID, "attempt_id", a.ID, "cause", w.cause, "refused_because", why,
			"effect", "the task waits for its next step")
		if scheduleTransientWait(log, r, t, a, w.cause, why) {
			waiting = true
		} else {
			t.State, t.Reason = "failed", a.Reason
			refreshRunState(r)
		}
		r.touch()
		return nil
	})
	if err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	if waiting {
		s.armTransientRetries(runID)
	}
	return nil
}

// armTransientRetries arms the wake for every waiting task of the run, so the
// executor passes when each wait is over. Nothing polls. Timers are not
// saved: Reconcile arms them again, which includes the catch-up pass after a
// restart.
func (s *Store) armTransientRetries(runID seam.OpaqueID) {
	type timer struct {
		attempt seam.OpaqueID
		at      time.Time
	}
	var timers []timer
	_ = s.read(runID, func(r *runDoc) error {
		if r.StopRequested {
			return nil
		}
		for _, t := range r.Tasks {
			if t.waitingToRetry() {
				timers = append(timers, timer{t.Retry.AttemptID, parseTime(t.Retry.NextAt)})
			}
		}
		return nil
	})
	for _, t := range timers {
		s.armTransientRetry(runID, t.attempt, t.at)
	}
}

func (s *Store) armTransientRetry(runID, attemptID seam.OpaqueID, at time.Time) {
	delay := max(at.Sub(transientClock()), 0) + 250*time.Millisecond
	s.stall.mu.Lock()
	defer s.stall.mu.Unlock()
	if s.stall.retry[attemptID] != nil {
		return
	}
	if s.stall.retry == nil {
		s.stall.retry = make(map[seam.OpaqueID]*time.Timer)
	}
	s.stall.retry[attemptID] = time.AfterFunc(delay, func() { s.transientRetryDue(runID, attemptID) })
	s.log.Debug("DAG transient retry armed", "module", "dag", "run_id", runID, "attempt_id", attemptID, "due_in", delay.Round(time.Second).String())
}

func (s *Store) transientRetryDue(runID, attemptID seam.OpaqueID) {
	s.stall.mu.Lock()
	delete(s.stall.retry, attemptID)
	wake := s.stall.wake
	s.stall.mu.Unlock()
	if s.lifetime.Err() != nil {
		return
	}
	if wake == nil {
		s.log.Warn("DAG transient retry due but no executor is attached", "module", "dag", "run_id", runID, "attempt_id", attemptID,
			"effect", "the task is started again at the next reconcile pass")
		return
	}
	s.log.Debug("DAG transient retry due", "module", "dag", "run_id", runID, "attempt_id", attemptID, "effect", "executor woken for one pass")
	wake()
}
