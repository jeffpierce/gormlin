package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadJobResultDAGParent resolves a parent work origin against the retained DAG
// attempt that owns it. found=false lets the host check non-DAG child evidence.
func (s *Store) ReadJobResultDAGParent(ctx context.Context, origin seam.OpaqueID) (seam.JobResultParentStatus, bool, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobResultParentStatus{}, false, err
	}
	if origin == "" {
		return seam.JobResultParentStatus{}, false, invalid("job_result_parent_origin", "The parent work origin is missing.")
	}
	run, err := s.runOfOrigin(origin)
	if err != nil || run == nil {
		return seam.JobResultParentStatus{}, false, err
	}
	task, attempt := run.attemptByOrigin(origin)
	if task == nil || attempt == nil {
		return seam.JobResultParentStatus{}, false, nil
	}
	state := seam.JobResultParentActive
	source := "dag_attempt_active"
	if terminalAttempt(attempt.State) || terminalDAGRun(run.State) {
		state, source = seam.JobResultParentEnded, "dag_attempt_or_run_terminal"
	}
	return seam.JobResultParentStatus{State: state, EvidenceSource: source, WorkOriginID: origin,
		RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID}, true, nil
}

func terminalDAGRun(state string) bool {
	return state == "completed" || state == "failed" || state == "cancelled" || state == "interrupted"
}
