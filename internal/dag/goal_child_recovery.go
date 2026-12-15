package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadRetainedGoalChild reads the exact run named by a durable worker
// admission. The run may have ended or been archived since the worker ran.
func (s *Store) ReadRetainedGoalChild(ctx context.Context, child seam.ChildAdmission) (seam.DAGGoalSource, bool, error) {
	var source seam.DAGGoalSource
	upstream := child.Upstream
	if upstream == nil || upstream.RunID == "" {
		return source, false, nil
	}
	if err := ctx.Err(); err != nil {
		return source, false, err
	}
	jobs, err := s.jobs()
	if err != nil {
		return source, false, err
	}
	job, _, err := jobs.ReadRetainedKindExact(kindDAG, string(upstream.RunID))
	if errors.Is(err, jobfiles.ErrRetainedEnvelopeMissing) {
		return source, false, nil
	}
	if err != nil {
		return source, false, err
	}
	run, err := decodeRun(job)
	if err != nil {
		return source, false, err
	}
	if run.RunID != upstream.RunID || child.ReceiptID == "" {
		return source, false, fmt.Errorf("dag: retained worker assignment %s has conflicting or incomplete run identity", child.WorkOriginID)
	}
	// A tag made after submission is not evidence of the worker's original
	// attribution. Only recover the goal bound when this run was submitted.
	if run.GoalID == "" || run.GoalTagOperationID != "" {
		source.RunID = run.RunID
		return source, false, nil
	}
	task, attempt := run.attempt(upstream.AttemptID)
	if attempt == nil || task.ID != upstream.TaskID || attempt.WorkOriginID != child.WorkOriginID ||
		attempt.Admission == nil || attempt.Admission.ReceiptID != child.ReceiptID ||
		attempt.Admission.Child != child.Child {
		return source, false, fmt.Errorf("dag: retained run %s disagrees with worker assignment %s", run.RunID, child.WorkOriginID)
	}
	if attempt.OperationID == "" {
		return source, false, nil // an admission on its own is not executed work
	}
	if run.CallerOperationID == "" || run.CallerToolCallID == "" || run.GoalRevision == 0 {
		return source, false, fmt.Errorf("dag: retained run %s has incomplete goal provenance", run.RunID)
	}
	return seam.DAGGoalSource{RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID, WorkOriginID: child.WorkOriginID,
		OperationID: seam.OpaqueID(attempt.OperationID), PrincipalID: seam.OpaqueID(run.Principal),
		CallerOperationID: seam.OpaqueID(run.CallerOperationID), CallerToolCallID: seam.OpaqueID(run.CallerToolCallID),
		ParentConversationID: run.Parent.ConversationID, ParentStandingAgentID: run.Parent.StandingAgentID,
		RunGoalID: run.GoalID, RunGoalRevision: run.GoalRevision}, terminalAttempt(attempt.State), nil
}
