package dag

import (
	"context"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryHeldTask orders one more attempt: a chosen pool member or the pinned
// model for a rejected task (the reviewer then judges the new result), or the
// reviewer again when it gave no verdict. The ladder bound does not apply; the attempt limit (maxAttempts) does.
func (s *Store) retryHeldTask(ctx context.Context, cmd seam.DAGTaskCommand, by ruler, out seam.DAGMutation) (seam.DAGMutation, error) {
	run, err := s.admissionCopyRun(ctx, cmd.RunID)
	if err != nil {
		return out, err
	}
	x, _, kind, rv, err := s.reviewTarget(run, cmd)
	if err != nil {
		return out, err
	}
	if attemptBoundReached(x) { // admission would refuse ordinal 9; say so now instead of answering review_retried
		return out, s.refuseAtAttemptBound(cmd.RunID, x, cmd.Action)
	}
	// Another reviewed result would require another attempt from its reviewer.
	if attemptBoundReached(rv) {
		return out, s.refuseAtAttemptBound(cmd.RunID, rv, cmd.Action)
	}
	if kind == holdKindNoVerdict {
		return s.queueReviewerRerun(ctx, cmd, by, out, run)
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
		pools := s.reviewPools()
		if pools == nil {
			return out, invalid("retry_choice", "Route pools are unavailable.")
		}
		pool, found, perr := pools.Get(ctx, ref.PoolID)
		if admissionNeedsReconciliation(perr) {
			return out, perr
		}
		if perr != nil || !found || *member >= len(pool.Members) {
			return out, invalid("retry_choice", "The pool no longer has that member.")
		}
		minLevel = max(pool.Members[*member].LevelOf(), 0)
	}
	err = s.saveReviewRetry(ctx, cmd, run, func(r *runDoc) error {
		if useExactAdmissionRun(ctx, cmd.RunID) {
			if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
				return err
			}
		}
		if useExactAdmissionRun(ctx, cmd.RunID) {
			out.Revision = r.Revision
			if task := r.task(cmd.TaskID); task != nil {
				out.AttemptID = task.Current
			}
		}
		x, a, _, rv, err := s.reviewTarget(r, cmd)
		if err != nil {
			return err
		}
		if attemptBoundReached(x) {
			return s.refuseAtAttemptBound(cmd.RunID, x, cmd.Action)
		}
		if attemptBoundReached(rv) {
			return s.refuseAtAttemptBound(cmd.RunID, rv, cmd.Action)
		}
		current := x.Binding.RouteModel
		switch {
		case pinned && current != nil && current.IsPool(), member != nil && (current == nil || current.PoolID != ref.PoolID):
			return invalid("retry_choice", "The task route changed. Choose a retry for its current route.")
		}
		if err = reopenAtAdmission(ctx, r, x.ID); err != nil {
			return err
		}
		if rv == nil {
			return invalid("retry_choice", "Choose \"rerun\" to run the reviewer again.")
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
		if useExactAdmissionRun(ctx, cmd.RunID) {
			out.AttemptID, out.Revision = a.ID, r.Revision
		}
		attachControlReplayMarker(ctx, r, out)
		return nil
	})
	return out, err
}
