package dag

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errNotReviewHold: the task has no review hold now (already ruled, or never held).
// A ruling on it is a success with the disposition no_review_hold, not an error.
var errNotReviewHold = errors.New("dag: task is not held by a reviewer's verdict")

func isReviewHoldAction(a seam.DAGTaskAction) bool {
	return a == seam.DAGActionAcceptAnyway || a == seam.DAGActionRetryAt || a == seam.DAGActionCancelTask
}

// reviewTarget qualifies a ruling: the task is the one the command names,
// still holds on a reviewer's verdict, and the expected attempt is its
// current one (an expected attempt id from the caller is only a hint). rv is the reviewer of a rejected task. A ruling that starts
// work on a stopped run reopens it (reviewReopen).
func (s *Store) reviewTarget(r *runDoc, cmd seam.DAGTaskCommand) (x *taskDoc, a *attemptDoc, kind string, rv *taskDoc, err error) {
	if x, a, err = s.controlTarget(r, cmd); err != nil {
		return nil, nil, "", nil, err
	}
	if kind = reviewHoldKind(r, x); kind == "" {
		return nil, nil, "", nil, errNotReviewHold
	}
	if kind == holdKindRejected {
		rv = reviewerOf(r, x)
	}
	return x, a, kind, rv, nil
}

// reviewHoldControl carries out accept_anyway, retry_at and cancel_task on a
// task a reviewer's verdict holds. One path serves the operator surfaces and
// the dag tool: the operator rules on any run, an agent that may rule (mayRule) on its
// own run (the reason is optional), and any other agent is refused (reviewRuler). Every
// ruling writes a receipt naming who ruled on the attempt, in the run log and
// in the debug log.
func (s *Store) reviewHoldControl(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	ctx, flushNotifications := conversation.StateNotificationScope(ctx)
	defer flushNotifications()
	// accept_anyway and cancel_task only edit the saved run, so they act at once
	// and wait for no admission. retry_at orders a new attempt, which does admit.
	if cmd.Action == seam.DAGActionRetryAt {
		release, err := s.tryRunAdmission(ctx, cmd.RunID, true)
		if err != nil {
			return seam.DAGMutation{}, controlNotStarted{err}
		}
		var notices *admissionNotices
		ctx, notices = beginAdmissionNotices(ctx)
		defer releaseAdmission(release, notices)
	}
	by, err := s.reviewRuler(ctx, cmd)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	reopen, err := s.reviewReopen(ctx, cmd, by)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	ctx = withRunReopen(ctx, reopen)
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID}
	writeRuling := func(apply func(*runDoc) error) error {
		return s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
			if useExactAdmissionRun(ctx, cmd.RunID) {
				if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
					return err
				}
			}
			out.Revision = r.Revision
			if t := r.task(cmd.TaskID); t != nil {
				out.AttemptID = t.Current
			}
			if err := apply(r); err != nil {
				return err
			}
			out.Revision = r.Revision
			attachControlReplayMarker(ctx, r, out)
			return nil
		})
	}
	switch cmd.Action {
	case seam.DAGActionAcceptAnyway:
		out.Disposition = "review_accepted"
		err = writeRuling(func(r *runDoc) error { return s.acceptAnyway(ctx, r, cmd, by) })
	case seam.DAGActionCancelTask:
		out.Disposition = "review_cancelled"
		err = writeRuling(func(r *runDoc) error { return s.cancelHeldTask(r, cmd, by) })
	default:
		out.Disposition = "review_retried"
		out, err = s.retryHeldTask(ctx, cmd, by, out)
	}
	if errors.Is(err, errNotReviewHold) {
		out.Disposition, err = "no_review_hold", nil
		s.log.Info("DAG review ruling found no hold", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action, "command_id", cmd.CommandID,
			"effect", "nothing changed; the task has no reviewer hold now (already ruled, or never held)")
	}
	if !cmd.RetainedReviewRuling() {
		_ = s.read(cmd.RunID, func(r *runDoc) error {
			if t := r.task(cmd.TaskID); t != nil && out.AttemptID == "" {
				out.AttemptID = t.Current
			}
			return nil
		})
	}
	if marker := controlReplayFromContext(ctx); marker != nil && marker.Result.Revision != 0 {
		out = marker.Result
	} else if !cmd.RetainedReviewRuling() {
		out.Revision = s.catalogRevision()
	}
	if err == nil && out.Disposition != "no_review_hold" {
		s.logRunReopened(ctx, reopen, cmd.RunID, cmd.TaskID)
		s.admissionLogger(ctx).Info("DAG review hold ruled", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID,
			"action", cmd.Action, "ruled_by", by.Actor, "conversation_id", by.ConversationID, "standing_agent_id", by.StandingAgentID, "operation_id", by.OperationID,
			"reason_bytes", len(by.Reason), "retry_choice", cmd.RetryChoice, "disposition", out.Disposition, "receipt", true)
	}
	return out, err
}

func (s *Store) acceptAnyway(ctx context.Context, r *runDoc, cmd seam.DAGTaskCommand, by ruler) error {
	x, a, kind, rv, err := s.reviewTarget(r, cmd)
	if err != nil {
		return err
	}
	if err = reopenAtAdmission(ctx, r, x.ID); err != nil {
		return err
	}
	reason := "reviewer had no verdict"
	if kind == holdKindRejected {
		verdict := latestVerdict(rv)
		if verdict == nil {
			return invalid("review_verdict_missing", "The reviewer's rejection is unavailable; the hold remains unchanged.")
		}
		reason = summarize80(verdict.Reasons)
	}
	x.State, x.Reason, x.Pending = "completed", "", nil
	if kind == holdKindRejected {
		rv.State, rv.Reason = "completed", ""
		if va := r.currentAttempt(rv); va != nil && va.Verdict != nil {
			va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictOperatorAccepted, rulerLabel(by.Actor)
		}
	}
	a.Operator = ruling(cmd, by, reason)
	r.appendLog("operator_accept", string(x.ID), string(a.ID), "by "+rulerLabel(by.Actor)+": accepted anyway; rejection was: "+reason+rulingNote(by), "")
	refreshReadyTasks(r)
	refreshRunState(r)
	r.touch()
	return nil
}

func (s *Store) cancelHeldTask(r *runDoc, cmd seam.DAGTaskCommand, by ruler) error {
	x, a, kind, rv, err := s.reviewTarget(r, cmd)
	if err != nil {
		return err
	}
	x.State, x.Reason, x.Pending = "cancelled", "operator_cancelled", nil
	roots := []seam.OpaqueID{x.ID}
	if kind == holdKindRejected {
		rv.State, rv.Reason = "cancelled", "reviewed_task_cancelled"
		if va := r.currentAttempt(rv); va != nil && va.Verdict != nil {
			va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictOperatorCancelled, rulerLabel(by.Actor)
		}
		roots = append(roots, rv.ID)
	}
	cascaded := cancelDependents(r, roots)
	a.Operator = ruling(cmd, by, strings.Join(cascaded, ","))
	r.appendLog("operator_cancel", string(x.ID), string(a.ID), "by "+rulerLabel(by.Actor)+": task cancelled; dependents cancelled: "+strconv.Itoa(len(cascaded))+rulingNote(by), "")
	refreshRunState(r)
	r.touch()
	return nil
}

// cancelDependents cancels every task downstream of roots that never started.
func cancelDependents(r *runDoc, roots []seam.OpaqueID) []string {
	var keys []string
	seen := map[seam.OpaqueID]bool{}
	queue := append([]seam.OpaqueID(nil), roots...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range r.Edges {
			if e.Parent != cur || seen[e.Child] {
				continue
			}
			seen[e.Child] = true
			if t := r.task(e.Child); t != nil && len(t.Attempts) == 0 && (t.State == "pending" || t.State == "ready" || t.State == "held") {
				t.State, t.Reason, t.MergeConflict = "cancelled", "dependency_cancelled", nil
				r.appendLog("task_cancelled", string(t.ID), "", "dependency_cancelled", "")
				keys = append(keys, t.Key)
				queue = append(queue, t.ID)
			}
		}
	}
	return keys
}

// retryHeldTask orders one more attempt: a chosen pool member or the pinned
// model for a rejected task (the reviewer then judges the new result), or the
// reviewer again when it gave no verdict. The ladder bound does not apply.
func (s *Store) retryHeldTask(ctx context.Context, cmd seam.DAGTaskCommand, by ruler, out seam.DAGMutation) (seam.DAGMutation, error) {
	run, err := s.admissionCopyRun(ctx, cmd.RunID)
	if err != nil {
		return out, err
	}
	x, _, kind, _, err := s.reviewTarget(run, cmd)
	if err != nil {
		return out, err
	}
	if kind == holdKindNoVerdict {
		return s.rerunReviewer(ctx, cmd, by, out, x)
	}
	var member *int
	pinned := cmd.RetryChoice == "pinned"
	if after, ok := strings.CutPrefix(cmd.RetryChoice, "member:"); ok {
		i, convErr := strconv.Atoi(after)
		if convErr != nil || i < 0 {
			return out, invalid("retry_choice", "The retry choice names no pool member.")
		}
		member = &i
	}
	ref := x.Binding.RouteModel
	isPool := ref != nil && ref.IsPool()
	if (member == nil && !pinned) || (member != nil && !isPool) || (pinned && isPool) {
		return out, invalid("retry_choice", "The retry choice does not fit this task's route; use one of its review_hold.retry_choices.")
	}
	minLevel := 0
	if member != nil {
		if s.pools == nil {
			return out, invalid("retry_choice", "Route pools are unavailable.")
		}
		pool, found, perr := s.pools.Get(ctx, ref.PoolID)
		if admissionNeedsReconciliation(perr) {
			return out, perr
		}
		if perr != nil || !found || *member >= len(pool.Members) {
			return out, invalid("retry_choice", "The pool no longer has that member.")
		}
		minLevel = max(pool.Members[*member].LevelOf(), 0)
	}
	return out, s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
		x, a, _, rv, err := s.reviewTarget(r, cmd)
		if err != nil {
			return err
		}
		if err = reopenAtAdmission(ctx, r, x.ID); err != nil {
			return err
		}
		va := r.currentAttempt(rv)
		if va == nil || va.Verdict == nil {
			return invalid("retry_verdict", "The reviewer's verdict is missing.")
		}
		from := -1
		if a.Level != nil {
			from = *a.Level
		}
		x.Pending = &pendingEscalation{FromLevel: from, MinLevel: minLevel, Reasons: va.Verdict.Reasons, ReviewerTaskID: rv.ID, ReviewerAttemptID: va.ID,
			Actor: by.Actor, MemberIndex: member, Pinned: pinned}
		x.State, x.Reason = "pending", reasonEscalating
		rv.State, rv.Reason = "pending", reasonEscalating
		va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictEscalating, "retry ordered by "+rulerLabel(by.Actor)
		a.Operator = ruling(cmd, by, cmd.RetryChoice)
		r.appendLog("operator_retry", string(x.ID), string(a.ID), "by "+rulerLabel(by.Actor)+": retry at "+cmd.RetryChoice+", ladder bound bypassed"+rulingNote(by), "")
		refreshRunState(r)
		r.touch()
		attachControlReplayMarker(ctx, r, out)
		return nil
	})
}

// rerunReviewer admits a new attempt of a reviewer that gave no verdict.
func (s *Store) rerunReviewer(ctx context.Context, cmd seam.DAGTaskCommand, by ruler, out seam.DAGMutation, rv *taskDoc) (seam.DAGMutation, error) {
	if cmd.RetryChoice != "rerun" {
		return out, invalid("retry_choice", "Choose \"rerun\" to run the reviewer again.")
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, cmd.RunID)
	if err != nil {
		return out, err
	}
	attempt, err := s.admitTaskLocked(ctx, producer, cmd.RunID, rv.ID, true, cmd)
	if err != nil {
		return out, err
	}
	out.AttemptID = attempt.AttemptID
	return out, s.admissionMutate(ctx, cmd.RunID, func(r *runDoc) error {
		if _, a := r.attempt(attempt.AttemptID); a != nil {
			a.Operator = ruling(cmd, by, "reviewer run again")
			r.appendLog("operator_retry", string(rv.ID), string(a.ID), "by "+rulerLabel(by.Actor)+": reviewer run again"+rulingNote(by), "")
			r.touch()
			attachControlReplayMarker(ctx, r, out)
			return nil
		}
		return errNoChange
	})
}
