package dag

import (
	"context"
	"strconv"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.DAGWorkerVerdicts = (*Store)(nil)

// LogReviewVerdict records a reviewer task's verdict on the current attempt of
// the task it reviews. The reviewer is the accepted tool caller, never an
// argument, and each reviewer attempt logs one verdict. The host acts on a
// reject when the reviewer's attempt completes (settleVerdicts).
func (s *Store) LogReviewVerdict(ctx context.Context, actor seam.LiveControlActor, decision, reasons string) (seam.DAGReviewVerdict, error) {
	if decision != seam.DAGVerdictAccept && decision != seam.DAGVerdictReject {
		return seam.DAGReviewVerdict{}, invalid("verdict_decision", "A review verdict is accept or reject.")
	}
	if !utf8.ValidString(reasons) || (decision == seam.DAGVerdictReject && reasons == "") {
		return seam.DAGReviewVerdict{}, invalid("verdict_reasons", "A reject verdict needs 1 to 4096 bytes of reasons.")
	}
	originalBytes := len(reasons)
	reasons = truncateDAGWorkerText(reasons)
	target, err := s.qualifyWorkerOrigin(ctx, seam.DAGWorkerIdentity{OperationID: actor.OperationID, ToolCallID: actor.ToolCallID,
		StandingAgentID: actor.StandingAgentID, ConfigRevision: actor.ConfigRevision, Origin: actor.Origin}, false)
	if err == nil {
		err = s.refuseOffHostBranch(ctx, actor.Origin.Work.WorkOriginID)
	}
	if err != nil {
		s.log.Log(ctx, refusalLevel(err), "DAG review verdict refused", refusalAttrs(err, "verdict not recorded", "module", "dag", "decision", decision, "operation_id", actor.OperationID, "cause", diagnosticCause(err))...)
		return seam.DAGReviewVerdict{}, err
	}
	var out verdictDoc
	err = s.mutate(target.RunID, func(r *runDoc) error {
		t, a := r.attempt(target.AttemptID)
		if t == nil || a == nil || t.Current != a.ID {
			return invalid("verdict_attempt", "The reviewing worker's attempt is not its task's current attempt.")
		}
		if t.Spec.Reviews == "" {
			return invalid("verdict_not_reviewer", "This task does not review another task (its spec has no reviews).")
		}
		if err := stoppedBeforeReport(ctx, r, a); err != nil {
			return err
		}
		if a.Verdict != nil {
			return held("verdict_logged", "This reviewer attempt already logged its verdict.")
		}
		reviewed := r.taskByKey(t.Spec.Reviews)
		ra := r.currentAttempt(reviewed)
		if reviewed == nil || ra == nil {
			return invalid("verdict_target", "The reviewed task has no current attempt to judge.")
		}
		out = verdictDoc{Decision: decision, Reasons: reasons, ReviewedTaskID: reviewed.ID, ReviewedAttemptID: ra.ID, CreatedAt: now()}
		a.Verdict = &out
		r.appendLog("review_verdict", string(t.ID), string(a.ID), decision+" of "+reviewed.Key+" attempt "+strconv.Itoa(ra.Ordinal)+": "+summarize80(reasons), "")
		r.touch()
		return nil
	})
	if err != nil {
		s.log.Log(ctx, refusalLevel(err), "DAG review verdict refused", refusalAttrs(err, "verdict not recorded", "module", "dag", "decision", decision, "run_id", target.RunID, "task_id", target.TaskID,
			"attempt_id", target.AttemptID, "operation_id", actor.OperationID, "cause", diagnosticCause(err))...)
		return seam.DAGReviewVerdict{}, err
	}
	if len(reasons) != originalBytes {
		s.log.Info("DAG worker text truncated", "module", "dag", "receipt", true, "field", "verdict_reasons", "run_id", target.RunID,
			"task_id", target.TaskID, "original_bytes", originalBytes, "kept_bytes", len(reasons))
	}
	s.log.Info("DAG review verdict logged", "module", "dag", "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID,
		"decision", decision, "reviewed_task_id", out.ReviewedTaskID, "reviewed_attempt_id", out.ReviewedAttemptID, "reason_bytes", len(reasons))
	return verdictSnapshot(&out), nil
}

func verdictSnapshot(v *verdictDoc) seam.DAGReviewVerdict {
	return seam.DAGReviewVerdict{Decision: v.Decision, Reasons: v.Reasons, ReviewedTaskID: v.ReviewedTaskID, ReviewedAttemptID: v.ReviewedAttemptID,
		Outcome: v.Outcome, OutcomeReason: v.OutcomeReason, CreatedAt: parseTime(v.CreatedAt)}
}

func (r *runDoc) taskByKey(key string) *taskDoc {
	for _, t := range r.Tasks {
		if t.Key == key {
			return t
		}
	}
	return nil
}
