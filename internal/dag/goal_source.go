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
	caller, callerTool, digest := run.CallerOperationID, run.CallerToolCallID, run.CallerRequestHash
	parentConversation, parentStanding := string(run.Parent.ConversationID), string(run.Parent.StandingAgentID)
	if parentConversation == "" || parentStanding == "" {
		return out, invalid("goal_source_parent", "The accepted Jobs parent identity is inconsistent.")
	}
	out = seam.DAGGoalSource{RunID: target.RunID, TaskID: target.TaskID, AttemptID: target.AttemptID,
		WorkOriginID: target.WorkOriginID, OperationID: target.OperationID, PrincipalID: target.PrincipalID,
		CallerOperationID: seam.OpaqueID(caller), CallerToolCallID: seam.OpaqueID(callerTool), CallerRequestDigest: digest,
		ParentConversationID: seam.OpaqueID(parentConversation), ParentStandingAgentID: seam.OpaqueID(parentStanding)}
	return out, nil
}

var _ seam.DAGGoalSourceReader = (*Store)(nil)
