package dag

import (
	"context"
	"encoding/hex"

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
	if err != nil || run.Principal != string(target.PrincipalID) {
		return out, invalid("goal_source_run", "The accepted Jobs run is unavailable.")
	}
	caller, callerTool, digest := run.CallerOperationID, run.CallerToolCallID, run.CallerRequestHash
	parentConversation, parentStanding := string(run.Parent.ConversationID), string(run.Parent.StandingAgentID)
	if caller == "" {
		if callerTool != "" || digest != "" {
			return out, invalid("goal_source_caller", "The Jobs caller provenance is incomplete.")
		}
	} else if callerTool == "" || len(digest) != 64 {
		return out, invalid("goal_source_caller", "The accepted Jobs caller provenance is incomplete.")
	} else if _, err = hex.DecodeString(digest); err != nil {
		return out, invalid("goal_source_caller", "The accepted Jobs caller digest is invalid.")
	} else {
		actor, actorErr := s.acceptedDAGCallerActor(ctx, seam.OpaqueID(caller), callerTool, target.PrincipalID)
		if actorErr != nil {
			return out, actorErr
		}
		accepted, readErr := s.conversations.ReadAcceptedToolCaller(ctx, actor)
		if readErr != nil {
			return out, invalid("goal_source_caller", "The accepted Jobs caller is unavailable.")
		}
		if accepted.ConversationID != seam.OpaqueID(parentConversation) || accepted.StandingAgentID != seam.OpaqueID(parentStanding) {
			return out, invalid("goal_source_parent", "The accepted Jobs caller differs from its immutable parent coordinates.")
		}
	}
	if parentConversation == "" || parentStanding == "" {
		return out, invalid("goal_source_parent", "The accepted Jobs parent identity is inconsistent.")
	}
	out = seam.DAGGoalSource{RunID: target.RunID, TaskID: target.TaskID, AttemptID: target.AttemptID,
		WorkOriginID: target.WorkOriginID, OperationID: target.OperationID, PrincipalID: target.PrincipalID,
		CallerOperationID: seam.OpaqueID(caller), CallerToolCallID: seam.OpaqueID(callerTool), CallerRequestDigest: digest,
		ParentConversationID: seam.OpaqueID(parentConversation), ParentStandingAgentID: seam.OpaqueID(parentStanding)}
	return out, nil
}

func (s *Store) acceptedDAGCallerActor(ctx context.Context, operation seam.OpaqueID, toolCall string, principal seam.OpaqueID) (seam.LiveControlActor, error) {
	accepted, origin, endpoint, err := s.joinAcceptedDispatch(ctx, operation)
	if err != nil {
		return seam.LiveControlActor{}, err
	}
	if origin == nil || accepted.OperationID != operation || accepted.StandingAgentID == "" || accepted.ConversationID == "" || accepted.ConfigRevision.IsZero() {
		return seam.LiveControlActor{}, invalid("goal_source_caller", "The accepted Jobs caller provenance is invalid.")
	}
	o := *origin
	o.Endpoint = endpoint
	return seam.LiveControlActor{OperationID: operation, ToolCallID: toolCall, PrincipalID: principal,
		StandingAgentID: accepted.StandingAgentID, ConfigRevision: accepted.ConfigRevision, Origin: o}, nil
}

var _ seam.DAGGoalSourceReader = (*Store)(nil)
