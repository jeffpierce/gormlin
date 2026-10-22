package dag

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadDAGGoalSource binds a worker operation to the exact accepted Jobs run
// and its original caller tuple. It returns identity metadata only.
func (s *Store) ReadDAGGoalSource(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGGoalSource, error) {
	var out seam.DAGGoalSource
	if s == nil || s.ledger == nil {
		return out, invalid("goal_source_store", "The Jobs goal source is unavailable.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	target, err := s.qualifyWorkerTarget(ctx, tx, id)
	if err != nil {
		return out, err
	}
	var caller, callerTool, digest, parentConversation, parentStanding string
	err = tx.QueryRow(ctx, `SELECT COALESCE(caller_operation_id,''),COALESCE(caller_tool_call_id,''),COALESCE(caller_request_digest,''),parent_conversation_id,parent_standing_agent_id
	 FROM dag_runs WHERE run_id=? AND principal_id=?`, string(target.RunID), string(target.PrincipalID)).Scan(&caller, &callerTool, &digest, &parentConversation, &parentStanding)
	if errors.Is(err, sql.ErrNoRows) {
		return out, invalid("goal_source_run", "The accepted Jobs run is unavailable.")
	}
	if err != nil {
		return out, err
	}
	if caller == "" {
		if callerTool != "" || digest != "" {
			return out, invalid("goal_source_caller", "The Jobs caller provenance is incomplete.")
		}
	} else if callerTool == "" || len(digest) != 64 {
		return out, invalid("goal_source_caller", "The accepted Jobs caller provenance is incomplete.")
	} else if _, err = hex.DecodeString(digest); err != nil {
		return out, invalid("goal_source_caller", "The accepted Jobs caller digest is invalid.")
	} else {
		actor, actorErr := s.acceptedDAGCallerActor(ctx, tx, seam.OpaqueID(caller), callerTool, target.PrincipalID)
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

func (s *Store) acceptedDAGCallerActor(ctx context.Context, q workerTargetQuery, operation seam.OpaqueID, toolCall string, principal seam.OpaqueID) (seam.LiveControlActor, error) {
	var acceptedJSON, originJSON string
	if err := q.QueryRow(ctx, `SELECT accepted_json,origin_json FROM dispatch_intents WHERE operation_id=?`, string(operation)).Scan(&acceptedJSON, &originJSON); err != nil {
		return seam.LiveControlActor{}, invalid("goal_source_caller", "The accepted Jobs caller operation is unavailable.")
	}
	var accepted seam.Accepted
	var wrapper struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(acceptedJSON), &accepted) != nil || json.Unmarshal([]byte(originJSON), &wrapper) != nil || wrapper.Origin == nil ||
		accepted.OperationID != operation || accepted.StandingAgentID == "" || accepted.ConversationID == "" || accepted.ConfigRevision.IsZero() {
		return seam.LiveControlActor{}, invalid("goal_source_caller", "The accepted Jobs caller provenance is invalid.")
	}
	origin := *wrapper.Origin
	origin.Endpoint = wrapper.Endpoint
	return seam.LiveControlActor{OperationID: operation, ToolCallID: toolCall, PrincipalID: principal,
		StandingAgentID: accepted.StandingAgentID, ConfigRevision: accepted.ConfigRevision, Origin: origin}, nil
}

var _ seam.DAGGoalSourceReader = (*Store)(nil)
