package dag

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func isReviewHoldAction(a seam.DAGTaskAction) bool {
	return a == seam.DAGActionAcceptAnyway || a == seam.DAGActionRetryAt || a == seam.DAGActionCancelTask
}

// reviewTarget qualifies a ruling: the run is not stopped, the task is the
// one the command names, still holds on a reviewer's verdict, and the
// expected attempt is its current one. rv is the reviewer of a rejected task.
func reviewTarget(r *runDoc, cmd seam.DAGTaskCommand) (x *taskDoc, a *attemptDoc, kind string, rv *taskDoc, err error) {
	if r.StopRequested {
		return nil, nil, "", nil, held("run_stop_requested", "The DAG run has a durable Stop fence; no ruling may start work.")
	}
	if x, a, err = controlTarget(r, cmd); err != nil {
		return nil, nil, "", nil, err
	}
	if kind = reviewHoldKind(r, x); kind == "" {
		return nil, nil, "", nil, held("not_review_hold", "This task is not held by a reviewer's verdict.")
	}
	if kind == holdKindRejected {
		rv = reviewerOf(r, x)
	}
	return x, a, kind, rv, nil
}

func ruling(cmd seam.DAGTaskCommand, actor, reason string) *seam.DAGOperatorReceipt {
	return &seam.DAGOperatorReceipt{Action: cmd.Action, Actor: actor, Reason: reason, CreatedAt: time.Now().UTC()}
}

// reviewHoldControl carries out accept_anyway, retry_at and cancel_task on a
// task a reviewer's verdict holds. One path serves the operator surfaces and
// the dag tool's refusal; only the operator rules. A hold keeps all the work
// and blocks for a human, so the agent tree a reviewer gates cannot overrule
// it. Every ruling writes a receipt on the attempt, in the run log and in the
// debug log.
func (s *Store) reviewHoldControl(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	const actor = "operator"
	if cmd.FromAgent {
		return seam.DAGMutation{}, s.refuseAgentRuling(cmd)
	}
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: cmd.ExpectedAttemptID}
	var err error
	switch cmd.Action {
	case seam.DAGActionAcceptAnyway:
		out.Disposition = "review_accepted"
		err = s.mutate(cmd.RunID, func(r *runDoc) error { return s.acceptAnyway(r, cmd, actor) })
	case seam.DAGActionCancelTask:
		out.Disposition = "review_cancelled"
		err = s.mutate(cmd.RunID, func(r *runDoc) error { return s.cancelHeldTask(r, cmd, actor) })
	default:
		out.Disposition = "review_retried"
		out, err = s.retryHeldTask(ctx, cmd, actor, out)
	}
	out.Revision = s.catalogRevision()
	if err == nil {
		s.log.Info("DAG review hold ruled", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "attempt_id", cmd.ExpectedAttemptID,
			"action", cmd.Action, "actor", actor, "retry_choice", cmd.RetryChoice, "disposition", out.Disposition, "receipt", true)
	}
	return out, err
}

func (s *Store) acceptAnyway(r *runDoc, cmd seam.DAGTaskCommand, actor string) error {
	x, a, kind, rv, err := reviewTarget(r, cmd)
	if err != nil {
		return err
	}
	reason := "reviewer had no verdict"
	x.State, x.Reason, x.Pending = "completed", "", nil
	if kind == holdKindRejected {
		reason = summarize80(latestVerdict(rv).Reasons)
		rv.State, rv.Reason = "completed", ""
		if va := r.currentAttempt(rv); va != nil && va.Verdict != nil {
			va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictOperatorAccepted, actor
		}
	}
	a.Operator = ruling(cmd, actor, reason)
	r.appendLog("operator_accept", string(x.ID), string(a.ID), "by "+actor+": accepted anyway; rejection was: "+reason, "")
	refreshReadyTasks(r)
	refreshRunState(r)
	r.touch()
	return nil
}

func (s *Store) cancelHeldTask(r *runDoc, cmd seam.DAGTaskCommand, actor string) error {
	x, a, kind, rv, err := reviewTarget(r, cmd)
	if err != nil {
		return err
	}
	x.State, x.Reason, x.Pending = "cancelled", "operator_cancelled", nil
	roots := []seam.OpaqueID{x.ID}
	if kind == holdKindRejected {
		rv.State, rv.Reason = "cancelled", "reviewed_task_cancelled"
		if va := r.currentAttempt(rv); va != nil && va.Verdict != nil {
			va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictOperatorCancelled, actor
		}
		roots = append(roots, rv.ID)
	}
	cascaded := cancelDependents(r, roots)
	a.Operator = ruling(cmd, actor, strings.Join(cascaded, ","))
	r.appendLog("operator_cancel", string(x.ID), string(a.ID), "by "+actor+": task cancelled; dependents cancelled: "+strconv.Itoa(len(cascaded)), "")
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
				t.State, t.Reason = "cancelled", "dependency_cancelled"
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
func (s *Store) retryHeldTask(ctx context.Context, cmd seam.DAGTaskCommand, actor string, out seam.DAGMutation) (seam.DAGMutation, error) {
	run, err := s.copyRun(cmd.RunID)
	if err != nil {
		return out, err
	}
	x, _, kind, _, err := reviewTarget(run, cmd)
	if err != nil {
		return out, err
	}
	if kind == holdKindNoVerdict {
		return s.rerunReviewer(ctx, cmd, actor, out, x)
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
		if perr != nil || !found || *member >= len(pool.Members) {
			return out, invalid("retry_choice", "The pool no longer has that member.")
		}
		minLevel = max(pool.Members[*member].LevelOf(), 0)
	}
	return out, s.mutate(cmd.RunID, func(r *runDoc) error {
		x, a, _, rv, err := reviewTarget(r, cmd)
		if err != nil {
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
			Actor: actor, MemberIndex: member, Pinned: pinned}
		x.State, x.Reason = "pending", reasonEscalating
		rv.State, rv.Reason = "pending", reasonEscalating
		va.Verdict.Outcome, va.Verdict.OutcomeReason = seam.DAGVerdictEscalating, "retry ordered by "+actor
		a.Operator = ruling(cmd, actor, cmd.RetryChoice)
		r.appendLog("operator_retry", string(x.ID), string(a.ID), "by "+actor+": retry at "+cmd.RetryChoice+", ladder bound bypassed", "")
		refreshRunState(r)
		r.touch()
		return nil
	})
}

// rerunReviewer admits a new attempt of a reviewer that gave no verdict.
func (s *Store) rerunReviewer(ctx context.Context, cmd seam.DAGTaskCommand, actor string, out seam.DAGMutation, rv *taskDoc) (seam.DAGMutation, error) {
	if cmd.RetryChoice != "rerun" {
		return out, invalid("retry_choice", "Choose \"rerun\" to run the reviewer again.")
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, cmd.RunID)
	if err != nil {
		return out, err
	}
	attempt, err := s.admitTask(ctx, producer, cmd.RunID, rv.ID, true)
	if err != nil {
		return out, err
	}
	out.AttemptID = attempt.AttemptID
	return out, s.mutate(cmd.RunID, func(r *runDoc) error {
		if _, a := r.attempt(attempt.AttemptID); a != nil {
			a.Operator = ruling(cmd, actor, "reviewer run again")
			r.appendLog("operator_retry", string(rv.ID), string(a.ID), "by "+actor+": reviewer run again", "")
			r.touch()
			return nil
		}
		return errNoChange
	})
}

// refuseAgentRuling is the typed refusal an agent gets for any review-hold
// ruling: the hold waits for the operator in Board or Jobs, and the message
// names the host's hold summary.
func (s *Store) refuseAgentRuling(cmd seam.DAGTaskCommand) error {
	summary := "this task is not held by a reviewer"
	_ = s.read(cmd.RunID, func(r *runDoc) error {
		if t := r.task(cmd.TaskID); t != nil {
			if h := s.reviewHold(context.Background(), r, t); h != nil {
				summary = h.Summary
			}
		}
		return nil
	})
	s.log.Info("DAG review-hold ruling refused", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action,
		"cause", "review_hold_operator_only", "receipt", true, "effect", "hold unchanged; waits for the operator")
	return held("review_hold_operator_only", "Review-hold rulings are the operator's. "+summary+". The hold waits for the operator's ruling in Board or Jobs; the agent cannot accept, retry or cancel it.")
}
