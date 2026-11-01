package dag

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyRetainedWorker proves a retained worker identity (the one a review
// proposal kept) against the run's own jobs file, with no help from the
// process-memory invocation chain: the accepted child admission that
// attempt.Admission retains names the origin, child conversation, standing
// agent and upstream run/task/attempt. The accepted envelope's head and
// generation are not durable here, so the returned Child carries only the
// conversation identity. reviewOnly mirrors QualifyReviewOrigin (post-result
// provenance) versus QualifyWorkerTarget (an attempt that must still be live).
func (s *Store) QualifyRetainedWorker(ctx context.Context, id seam.DAGWorkerIdentity, reviewOnly bool) (seam.DAGWorkerTarget, error) {
	var out seam.DAGWorkerTarget
	if s == nil {
		return out, invalid("retained_worker_store", "The DAG store is missing.")
	}
	if id.OperationID == "" || id.StandingAgentID == "" || id.Origin.Kind != "work" || id.Origin.Work == nil || id.Origin.Work.WorkOriginID == "" {
		return out, invalid("worker_identity", "The retained worker identity is incomplete.")
	}
	w := id.Origin.Work
	run, err := s.runOfOrigin(w.WorkOriginID)
	if err != nil {
		return out, err
	}
	if run == nil {
		return out, invalid("worker_attempt_missing", "The current DAG worker attempt is unavailable.")
	}
	task, attempt := run.attemptByOrigin(w.WorkOriginID)
	if task.Current != attempt.ID || (!reviewOnly && terminalAttempt(attempt.State)) {
		return out, invalid("worker_attempt_terminal", "The current DAG worker attempt is no longer active.")
	}
	if reviewOnly && run.StopRequested {
		return out, invalid("review_run_stopped", "Review continuation is unavailable for a stopped run.")
	}
	ad := attempt.Admission
	if ad == nil {
		return out, invalid("worker_child_missing", "The accepted child admission is missing.")
	}
	if ad.WorkOriginID != w.WorkOriginID || ad.Child.StandingAgentID != id.StandingAgentID || ad.Upstream == nil ||
		ad.Upstream.RunID != run.RunID || ad.Upstream.TaskID != task.ID || ad.Upstream.AttemptID != attempt.ID {
		return out, invalid("worker_child_scope", "The accepted child identity is outside the current DAG attempt.")
	}
	revision, _ := strconv.ParseUint(id.ConfigRevision.String(), 10, 64)
	s.log.DebugContext(ctx, "dag.worker.retained_qualified", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
		"attempt_id", attempt.ID, "work_origin_id", w.WorkOriginID, "operation_id", id.OperationID, "review_only", reviewOnly)
	return seam.DAGWorkerTarget{
		RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID,
		WorkOriginID: w.WorkOriginID, InvocationID: w.InvocationID, OperationID: id.OperationID,
		PrincipalID: seam.OpaqueID(run.Principal), StandingAgentID: ad.Child.StandingAgentID, ConfigRevision: revision,
		Child: seam.ConversationCoordinate{ConversationID: ad.Child.ConversationID, StandingAgentID: ad.Child.StandingAgentID},
	}, nil
}
