package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const reasonEscalating = "review_rejected_escalating"

// settleVerdicts acts on verdicts of reviewer attempts that completed. It runs
// inside Reconcile's mutate, after attempts are observed and before readiness
// is refreshed, so no task downstream of a rejected review is ever readied.
// A reject orders one level up for pool tasks, up to two steps above the
// original level; a pinned model, an exhausted ladder or an unknown level
// holds the reviewed task with the reviewer's reasons.
func (s *Store) settleVerdicts(r *runDoc) bool {
	changed := false
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if t.Spec.Reviews == "" || a == nil || a.State != "completed" {
			continue
		}
		if a.Verdict == nil {
			if !loggedFor(r, "review_no_verdict", a.ID) {
				// Silence is not approval: the reviewer holds, and so do tasks behind it.
				t.State, t.Reason = "held", "review_no_verdict"
				r.appendLog("review_no_verdict", string(t.ID), string(a.ID), "the reviewer finished without logging a verdict; it holds for the operator", "")
				s.log.Warn("DAG reviewer finished without a verdict", "module", "dag", "run_id", r.RunID, "task_id", t.ID, "attempt_id", a.ID, "receipt", true, "effect", "reviewer and tasks behind it hold for the operator")
				changed = true
			}
			continue
		}
		v := a.Verdict
		if v.Outcome != "" {
			continue
		}
		changed = true
		x := r.task(v.ReviewedTaskID)
		xa := r.currentAttempt(x)
		switch {
		case v.Decision == seam.DAGVerdictAccept:
			v.Outcome = seam.DAGVerdictAccepted
			r.appendLog("review_accepted", string(t.ID), string(a.ID), "", "")
		case x == nil || xa == nil || xa.ID != v.ReviewedAttemptID:
			v.Outcome, v.OutcomeReason = seam.DAGVerdictStale, "reviewed_task_moved_on"
			r.appendLog("review_stale", string(t.ID), string(a.ID), "the reviewed task already has a newer attempt", "")
		default:
			s.orderEscalation(r, t, a, x, xa)
		}
	}
	return changed
}

func (s *Store) orderEscalation(r *runDoc, t *taskDoc, a *attemptDoc, x *taskDoc, xa *attemptDoc) {
	v := a.Verdict
	cause := ""
	switch {
	case x.Binding.RouteModel == nil || !x.Binding.RouteModel.IsPool():
		cause = "review_rejected_pinned_model"
	case xa.Level == nil || x.Attempts[0].Level == nil:
		cause = "review_rejected_level_unknown"
	case *xa.Level+1 > 3 || *xa.Level+1-*x.Attempts[0].Level > maxEscalationSteps:
		cause = "review_rejected_exhausted"
	}
	if cause != "" {
		s.holdReviewed(r, t, a, x, cause)
		return
	}
	level := *xa.Level
	x.Pending = &pendingEscalation{FromLevel: level, MinLevel: level + 1, Reasons: v.Reasons, ReviewerTaskID: t.ID, ReviewerAttemptID: a.ID}
	x.State, x.Reason = "pending", reasonEscalating
	t.State, t.Reason = "pending", reasonEscalating
	v.Outcome, v.OutcomeReason = seam.DAGVerdictEscalating, fmt.Sprintf("level %d to at least %d", level, level+1)
	r.appendLog("review_rejected", string(x.ID), string(xa.ID), fmt.Sprintf("reviewer %s rejected attempt %d at level %d; ordering level %d or above: %s", t.Key, xa.Ordinal, level, level+1, summarize80(v.Reasons)), "")
	s.log.Info("DAG review rejected: escalating", "module", "dag", "run_id", r.RunID, "task_id", x.ID, "attempt_id", xa.ID, "reviewer_task_id", t.ID,
		"reviewer_attempt_id", a.ID, "from_level", level, "min_level", level+1, "receipt", true)
}

// holdReviewed holds the reviewed task (and its reviewer) for the operator
// with the reviewer's reasons; no further attempt is ordered.
func (s *Store) holdReviewed(r *runDoc, t *taskDoc, a *attemptDoc, x *taskDoc, cause string) {
	v := a.Verdict
	reason := cause + ": " + v.Reasons
	reason = cutText(reason, 600)
	x.State, x.Reason, x.Pending = "held", reason, nil
	t.State, t.Reason = "held", cause
	v.Outcome, v.OutcomeReason = seam.DAGVerdictHeld, cause
	r.appendLog("review_held", string(x.ID), string(x.Current), cause+": "+summarize80(v.Reasons), "")
	s.log.Warn("DAG review rejected: task held for the operator", "module", "dag", "run_id", r.RunID, "task_id", x.ID, "reviewer_task_id", t.ID,
		"reviewer_attempt_id", a.ID, "cause", cause, "receipt", true, "effect", "reviewed task and its dependents wait for the operator")
}

func loggedFor(r *runDoc, event string, attempt seam.OpaqueID) bool {
	for _, l := range r.Logs {
		if l.Event == event && l.AttemptID == string(attempt) {
			return true
		}
	}
	return false
}

// advanceReviews admits what rejections ordered: the reviewed task's next
// attempt one level up, then, once that attempt completes, the reviewer's own
// next attempt over the new result.
func (s *Store) advanceReviews(ctx context.Context, producer *conversation.WorkProducer, runID seam.OpaqueID) {
	type step struct {
		task    seam.OpaqueID
		reviews bool
	}
	var steps []step
	if err := s.read(runID, func(r *runDoc) error {
		if r.StopRequested {
			return nil
		}
		for _, t := range r.Tasks {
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
	}); err != nil {
		s.log.Warn("DAG review steps not read", "module", "dag", "run_id", runID, "cause", diagnosticCause(err),
			"effect", "escalations ordered by reviewers wait for the next reconcile")
		return
	}
	for _, st := range steps {
		if _, err := s.admitTask(ctx, producer, runID, st.task, true); err != nil {
			s.log.Info("DAG review step refused", "module", "dag", "run_id", runID, "task_id", st.task, "reviewer_rerun", st.reviews, "cause", diagnosticCause(err))
			var typedErr seam.TypedError
			if !st.reviews && errors.As(err, &typedErr) && typedErr.UnderlyingCause.Type == causeNoHigherMember {
				s.holdAfterRefusal(runID, st.task)
			}
		}
	}
}

// holdAfterRefusal holds a task whose ordered escalation can never be admitted.
func (s *Store) holdAfterRefusal(runID, taskID seam.OpaqueID) {
	if err := s.mutate(runID, func(r *runDoc) error {
		x := r.task(taskID)
		if x == nil || x.Pending == nil {
			return errNoChange
		}
		t := r.task(x.Pending.ReviewerTaskID)
		_, a := r.attempt(x.Pending.ReviewerAttemptID)
		if t == nil || a == nil || a.Verdict == nil {
			return errNoChange
		}
		s.holdReviewed(r, t, a, x, causeNoHigherMember)
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		s.log.Warn("DAG review hold not written", "module", "dag", "run_id", runID, "task_id", taskID, "receipt", true,
			"cause", diagnosticCause(err), "effect", "the task's escalation can never be admitted but it is not held yet; the next reconcile retries the hold")
	}
}
