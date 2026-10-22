package seam

import (
	"context"
	"time"
)

// GoalDAGRunQuery scopes an observation to one Goal and its recorded target
// chain. The DAG reader returns canonical submissions; it does not infer
// selection and resolves each caller's immutable snapshot independently.
type GoalDAGRunQuery struct {
	GoalID                OpaqueID
	PrincipalID           OpaqueID
	StandingAgentID       OpaqueID
	TargetConversationIDs []OpaqueID
}

// GoalDAGRunObservation contains identity and lifecycle only, never submitted
// task instructions or provider output.
type GoalDAGRunObservation struct {
	RunID                    OpaqueID  `json:"run_id"`
	CallerOperationID        OpaqueID  `json:"caller_operation_id"`
	CallerToolCallID         OpaqueID  `json:"caller_tool_call_id"`
	CallerRequestDigest      string    `json:"caller_request_digest"`
	PrincipalID              OpaqueID  `json:"principal_id"`
	ParentConversationID     OpaqueID  `json:"parent_conversation_id"`
	CallerStandingAgentID    OpaqueID  `json:"caller_standing_agent_id"`
	GoalOwnerStandingAgentID OpaqueID  `json:"goal_owner_standing_agent_id"`
	State                    string    `json:"state"`
	Revision                 int64     `json:"revision"`
	CreatedAt                time.Time `json:"created_at"`
	GoalID                   OpaqueID  `json:"goal_id"`
	GoalRevision             uint64    `json:"goal_revision"`
}

// GoalDAGRunReader reads all productive canonical runs selected for this Goal.
type GoalDAGRunReader interface {
	ReadGoalDAGRuns(context.Context, GoalDAGRunQuery) ([]GoalDAGRunObservation, error)
}
