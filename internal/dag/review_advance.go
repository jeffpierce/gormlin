package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// advanceReviews admits what rejections ordered: the reviewed task's next
// attempt one level up, then, once that attempt completes, the reviewer's own
// next attempt over the new result. The pass is one unit (dag.review.advance);
// each admission it tries is a child (dag.review.step).
func (s *Store) advanceReviews(ctx context.Context, producer *conversation.WorkProducer, runID seam.OpaqueID) (err error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	ctx, unit := startDAGUnit(ctx, s.log, unitReviewAdvance)
	unit.Set("run_id", string(runID))
	admitted, held, reserved := 0, 0, 0 // reserved: steps that failed after saving
	var holdErr error                   // a fallback hold's save error: recorded, not returned
	defer unit.End(&err)
	defer func() { settleAdvance(unit, admitted > 0 || held > 0 || reserved > 0, holdErr, err) }()
	release, err := s.tryRunAdmission(ctx, runID, true)
	if err != nil {
		return err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	type step struct {
		task    seam.OpaqueID
		reviews bool
	}
	var steps []step
	stop := unit.Stage("read_steps")
	err = s.admissionRead(ctx, runID, func(r *runDoc) error {
		if r.StopRequested {
			return nil
		}
		for _, t := range r.Tasks {
			if t.QueuedRetry != nil {
				continue
			}
			if t.Pending != nil && t.State == "pending" && t.Reason == reasonEscalating {
				steps = append(steps, step{task: t.ID})
			}
			a := r.currentAttempt(t)
			if t.Spec.Reviews == "" || a == nil || a.Verdict == nil || a.Verdict.Outcome != seam.DAGVerdictEscalating || t.Reason != reasonEscalating {
				continue
			}
			x := r.task(a.Verdict.ReviewedTaskID)
			xa := r.currentAttempt(x)
			if x != nil && xa != nil && xa.ID != a.Verdict.ReviewedAttemptID && x.State == "completed" && hasOutcome(xa, string(seam.OutcomeCompleted)) {
				steps = append(steps, step{task: t.ID, reviews: true})
			}
		}
		return nil
	})
	stop()
	if err != nil {
		return err
	}
	unit.Count("steps", int64(len(steps)))
	for _, st := range steps {
		reached, stepErr := s.admitReviewStep(ctx, producer, runID, st.task, st.reviews)
		if stepErr == nil {
			admitted++
			unit.Count("steps_admitted", 1)
			continue
		}
		unit.Count("steps_refused", 1)
		if reached > admissionNothing {
			reserved++
			unit.Count("steps_failed_after_reservation", 1)
		}
		if admissionNeedsReconciliation(stepErr) {
			return stepErr // a later yield: what was admitted or held stays committed
		}
		var typedErr seam.TypedError
		if !st.reviews && errors.As(stepErr, &typedErr) && typedErr.UnderlyingCause.Type == causeNoHigherMember {
			ok, e := s.holdAfterRefusalContext(ctx, runID, st.task)
			if ok {
				held++
				unit.Count("holds_saved", 1)
			}
			if e != nil {
				unit.Count(unsavedCount("holds", e), 1)
				if holdErr == nil {
					holdErr = e
				}
			}
		}
	}
	switch {
	case len(steps) == 0:
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
	case admitted > 0 || held > 0 || reserved > 0:
		unit.SetEffect(seam.EffectCommitted)
	default:
		unit.SetEffect(seam.EffectNone)
	}
	return nil
}

// admitReviewStep admits one ordered step and reports how far it got. A DAG
// refusal here is routine (the task is not admissible yet, or can never be and
// is then held), so it ends refused with its cause, unmarked: it follows the
// floor at INFO. A failure after the reservation was saved, or after a child
// was enrolled, keeps that committed effect (admission_reached).
func (s *Store) admitReviewStep(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, reviewerRerun bool) (reached admissionReached, err error) {
	ctx, unit := startDAGUnit(ctx, s.log, unitReviewStep)
	unit.Set("run_id", string(runID))
	unit.Set("task_id", string(taskID))
	unit.Set("reviewer_rerun", reviewerRerun)
	defer endAfterRelease(ctx, unit, &err)
	ctx, progress := withAdmissionProgress(ctx)
	defer func() {
		reached = *progress
		if err != nil {
			unit.Set("admission_reached", reached.String())
		}
		settleStep(unit, reached, err)
	}()
	snap, err := s.admitTaskLocked(ctx, producer, runID, taskID, true)
	if err == nil {
		unit.Set("attempt_id", string(snap.AttemptID))
		unit.SetEffect(seam.EffectCommitted)
	}
	return reached, err
}

// settleAdvance ends the advance pass. A fallback hold that did not save is a
// failure an operator must see; a later yield is routine and repeats, so it
// does not replace that cause (later_yield marks it).
func settleAdvance(u *diag.Unit, committed bool, holdErr, err error) {
	if err == nil || (holdErr != nil && admissionNeedsReconciliation(err)) {
		if err != nil {
			u.Set("later_yield", true)
		}
		settlePass(u, seam.PhaseCommit, committed, holdErr)
		return
	}
	settlePass(u, seam.PhaseReconciliation, committed, err)
}

// settleStep ends a failed step: a routine refusal before anything was saved
// stays refused with no effect; anything saved first is kept (settlePass).
func settleStep(u *diag.Unit, reached admissionReached, err error) {
	if err == nil {
		return
	}
	if reached == admissionNothing {
		settleUnitOnError(u, seam.PhaseReconciliation, &err)
		return
	}
	settlePass(u, seam.PhaseReconciliation, true, err)
}

// holdAfterRefusal holds a task whose ordered escalation can never be admitted.
func (s *Store) holdAfterRefusal(runID, taskID seam.OpaqueID) {
	_, _ = s.holdAfterRefusalContext(context.Background(), runID, taskID)
}

// holdAfterRefusalContext is one unit (dag.review.hold), written after the
// run write: held when the hold was saved, noop when there was nothing to
// hold, and a failure with its cause when the write did not take.
func (s *Store) holdAfterRefusalContext(ctx context.Context, runID, taskID seam.OpaqueID) (held bool, err error) {
	ctx, unit := startDAGUnit(ctx, s.log, unitReviewHoldSave)
	unit.Set("run_id", string(runID))
	unit.Set("task_id", string(taskID))
	defer endAfterRelease(ctx, unit, &err)
	defer settleUnitOnError(unit, seam.PhaseCommit, &err)
	rec := &transitions{}
	err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		rec.reset()
		x := r.task(taskID)
		if x == nil || x.QueuedRetry != nil || x.Pending == nil {
			return errNoChange
		}
		t := r.task(x.Pending.ReviewerTaskID)
		_, a := r.attempt(x.Pending.ReviewerAttemptID)
		if t == nil || a == nil || a.Verdict == nil {
			return errNoChange
		}
		s.holdReviewed(rec, r, t, a, x, causeNoHigherMember)
		refreshRunState(r)
		r.touch()
		return nil
	})
	if err != nil {
		return false, err
	}
	if len(rec.rows) == 0 {
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
		return false, nil
	}
	row := rec.rows[0]
	unit.Set("attempt_id", string(row.attempt))
	for _, f := range row.fields {
		unit.Set(f.Key, f.Value.Any())
	}
	unit.SetOutcome(seam.UnitOutcomeHeld)
	unit.SetCause(row.cause)
	unit.SetEffect(seam.EffectCommitted)
	return true, nil
}
