package dag

import (
	"context"
	"errors"
	"time"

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
	tally := &advanceTally{unit: unit}
	defer unit.End(&err)
	defer func() { tally.settle(err) }()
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
			if t.Spec.Reviews == "" || a == nil || a.Verdict == nil || a.Verdict.Outcome != seam.DAGVerdictEscalating || !awaitingEscalationAdvance(t) {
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
		if tally.step(reached, stepErr) {
			return stepErr // a later yield: what was admitted or held stays committed
		}
		var typedErr seam.TypedError
		if !st.reviews && errors.As(stepErr, &typedErr) && typedErr.UnderlyingCause.Type == causeNoHigherMember {
			tally.hold(s.holdAfterRefusalContext(ctx, runID, st.task))
		}
	}
	tally.finish(len(steps))
	return nil
}

func awaitingEscalationAdvance(t *taskDoc) bool {
	if t.Reason == reasonEscalating {
		return true
	}
	return t.State == "cancelled" && (t.Reason == "reviewed_task_cancelled" || t.Reason == "reviewed_task_failed")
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
// hold, and a failure with its cause when the write did not take. The unit
// starts once the write returned, so it can carry the held attempt's
// invocation operation; the write's time is its save stage.
func (s *Store) holdAfterRefusalContext(ctx context.Context, runID, taskID seam.OpaqueID) (held bool, err error) {
	rec := &transitions{}
	started := time.Now()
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
	saveTime := time.Since(started)
	var row transition
	if len(rec.rows) > 0 {
		row = rec.rows[0]
	}
	ctx, unit := diag.StartUnit(ctx, s.log, diag.UnitSpec{Kind: unitReviewHoldSave, Module: seam.ModuleDAG, OperationID: seam.OpaqueID(row.operation)})
	defer endAfterRelease(ctx, unit, &err)
	defer settleUnitOnError(unit, seam.PhaseCommit, &err)
	unit.AddStage("save", saveTime)
	unit.Set("run_id", string(runID))
	unit.Set("task_id", string(taskID))
	if row.attempt != "" {
		unit.Set("attempt_id", string(row.attempt))
	}
	if err != nil {
		return false, err
	}
	if len(rec.rows) == 0 {
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
		return false, nil
	}
	for _, f := range row.fields {
		unit.Set(f.Key, f.Value.Any())
	}
	unit.SetOutcome(seam.UnitOutcomeHeld)
	unit.SetCause(row.cause)
	unit.SetEffect(seam.EffectCommitted)
	return true, nil
}
