package dag

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const reasonEscalating = "review_rejected_escalating"

// settleVerdicts acts on verdicts of reviewer attempts that completed. It runs
// inside Reconcile's mutate, after attempts are observed and before readiness
// is refreshed, so no task downstream of a rejected review is ever readied.
// A reject orders one level up for pool tasks, up to two steps above the
// original level; a pinned model, an exhausted ladder or an unknown level
// holds the reviewed task with the reviewer's reasons.
//
// Each change it makes is added to rec and written as an event only once the
// run file holds it (commitReconciledSaved).
func (s *Store) settleVerdicts(rec *transitions, r *runDoc) bool {
	if r.StopRequested {
		return false
	}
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
				// No hold wake follows this one, so the event is how an operator finds it.
				rec.add(transition{name: "reviewer_hold", held: true, actionable: true, task: t.ID, attempt: a.ID, operation: a.OperationID, cause: holdCause("review_no_verdict"),
					fields: []slog.Attr{slog.String("task_state", t.State)}})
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
			s.orderEscalation(rec, r, t, a, x, xa)
		}
	}
	return changed
}

func (s *Store) orderEscalation(rec *transitions, r *runDoc, t *taskDoc, a *attemptDoc, x *taskDoc, xa *attemptDoc) {
	v := a.Verdict
	cause := ""
	switch {
	case attemptBoundReached(x): // the ordered attempt would be refused at admission; hold now, once, with the true cause
		cause = causeAttemptBound
	case x.Binding.RouteModel == nil || !x.Binding.RouteModel.IsPool():
		cause = "review_rejected_pinned_model"
	case xa.Level == nil || x.Attempts[0].Level == nil:
		cause = "review_rejected_level_unknown"
	case *xa.Level+1 > 3 || *xa.Level+1-*x.Attempts[0].Level > maxEscalationSteps:
		cause = "review_rejected_exhausted"
	}
	if cause != "" {
		s.holdReviewed(rec, r, t, a, x, cause)
		return
	}
	level := *xa.Level
	x.Pending = &pendingEscalation{FromLevel: level, MinLevel: level + 1, Reasons: v.Reasons, ReviewerTaskID: t.ID, ReviewerAttemptID: a.ID}
	x.State, x.Reason = "pending", reasonEscalating
	t.State, t.Reason = "pending", reasonEscalating
	v.Outcome, v.OutcomeReason = seam.DAGVerdictEscalating, fmt.Sprintf("level %d to at least %d", level, level+1)
	r.appendLog("review_rejected", string(x.ID), string(xa.ID), fmt.Sprintf("reviewer %s rejected attempt %d at level %d; ordering level %d or above: %s", t.Key, xa.Ordinal, level, level+1, summarize80(v.Reasons)), "")
	rec.add(transition{name: "review_escalation", task: x.ID, attempt: xa.ID, operation: xa.OperationID, fields: []slog.Attr{
		slog.String("reviewer_task_id", string(t.ID)), slog.String("reviewer_attempt_id", string(a.ID)),
		slog.Int("from_level", level), slog.Int("min_level", level+1), slog.String("task_state", x.State)}})
}

// holdReviewed holds the reviewed task (and its reviewer) for the operator
// with the reviewer's reasons; no further attempt is ordered. The change is
// added to rec.
func (s *Store) holdReviewed(rec *transitions, r *runDoc, t *taskDoc, a *attemptDoc, x *taskDoc, cause string) {
	v := a.Verdict
	reason := cause + ": " + v.Reasons
	reason = cutText(reason, 600)
	x.State, x.Reason, x.Pending = "held", reason, nil
	t.State, t.Reason = "held", cause
	v.Outcome, v.OutcomeReason = seam.DAGVerdictHeld, cause
	r.appendLog("review_held", string(x.ID), string(x.Current), cause+": "+summarize80(v.Reasons), "")
	operation := ""
	if reviewed := r.currentAttempt(x); reviewed != nil {
		operation = reviewed.OperationID
		r.HoldWakes = append(r.HoldWakes, holdWake{
			Meta:     seam.InboxDAGHold{RunID: r.RunID, TaskID: x.ID, HoldID: a.ID, Generation: int64(reviewed.Ordinal), OwnerID: r.Parent.StandingAgentID},
			Question: "How should this reviewer rejection be resolved? (" + cause + ")",
			Evidence: cutText(v.Reasons, 8192), Review: true,
		})
	}
	fields := []slog.Attr{slog.String("reviewer_task_id", string(t.ID)), slog.String("reviewer_attempt_id", string(a.ID)), slog.String("task_state", x.State)}
	if cause == causeAttemptBound {
		fields = append(fields, slog.Int("attempts", len(x.Attempts)), slog.Int("max_attempts", maxAttempts),
			slog.String("effect", "no further attempt can start; the operator can accept_anyway or cancel_task"))
	}
	rec.add(transition{name: "review_hold", held: true, task: x.ID, attempt: x.Current, operation: operation, cause: holdCause(cause), fields: fields})
}

func loggedFor(r *runDoc, event string, attempt seam.OpaqueID) bool {
	for _, l := range r.Logs {
		if l.Event == event && l.AttemptID == string(attempt) {
			return true
		}
	}
	return false
}
