package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadDAGGoalSource binds a worker operation to the exact accepted Jobs run
// and its original caller tuple. It returns identity metadata only.
func (s *Store) ReadDAGGoalSource(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGGoalSource, error) {
	var out seam.DAGGoalSource
	if s == nil {
		return out, invalid("goal_source_store", "The Jobs goal source is unavailable.")
	}
	target, err := s.qualifyWorkerTarget(ctx, id)
	if err != nil {
		return out, err
	}
	run, err := s.copyRun(target.RunID)
	if err != nil {
		return out, invalid("goal_source_run", "The accepted Jobs run is unavailable.")
	}
	caller, callerTool := run.CallerOperationID, run.CallerToolCallID
	parentConversation, parentStanding := string(run.Parent.ConversationID), string(run.Parent.StandingAgentID)
	if parentConversation == "" || parentStanding == "" {
		return out, invalid("goal_source_parent", "The accepted Jobs parent identity is inconsistent.")
	}
	out = seam.DAGGoalSource{RunID: target.RunID, TaskID: target.TaskID, AttemptID: target.AttemptID,
		WorkOriginID: target.WorkOriginID, OperationID: target.OperationID, PrincipalID: target.PrincipalID,
		CallerOperationID: seam.OpaqueID(caller), CallerToolCallID: seam.OpaqueID(callerTool),
		ParentConversationID: seam.OpaqueID(parentConversation), ParentStandingAgentID: seam.OpaqueID(parentStanding),
		RunGoalID: run.GoalID, RunGoalRevision: run.GoalRevision}
	return out, nil
}

var _ seam.DAGGoalSourceReader = (*Store)(nil)

// RunCallerOperation is the operation that submitted a run (empty for a run
// started from the GUI), read from the run file.
func (s *Store) RunCallerOperation(ctx context.Context, runID seam.OpaqueID) (seam.OpaqueID, error) {
	var caller seam.OpaqueID
	err := s.read(runID, func(r *runDoc) error {
		caller = seam.OpaqueID(r.CallerOperationID)
		return nil
	})
	return caller, err
}
