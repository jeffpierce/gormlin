package seam

import (
	"context"
	"time"
)

// GoalExecutionCapture is a host-only admission hint. StandingAgentID names
// the current invocation target, which may differ from the inherited goal
// owner's standing agent. It is never decoded from tool or bridge JSON; any
// explicit goal identity comes from trusted inbox data.
type GoalExecutionCapture struct {
	OperationID     OpaqueID
	PrincipalID     OpaqueID
	StandingAgentID OpaqueID
	ConversationID  OpaqueID
	ExplicitGoalID  OpaqueID
	// AmbiguousExplicitGoalIDs records multiple distinct goal-owned inbox wakes
	// admitted into one turn. The operation remains unselected for allocation.
	AmbiguousExplicitGoalIDs []OpaqueID
	// Inherited attribution is host-stamped from an admitted child work origin.
	// It copies the goal owner's immutable snapshot to this fresh provider op;
	// StandingAgentID on the snapshot remains the goal owner, while the request's
	// StandingAgentID remains the child invocation target.
	InheritedParentOperationID OpaqueID
	InheritedWorkOriginID      OpaqueID
	DAGSource                  *DAGGoalSource
	WorkRole                   string
}

// DAGGoalSource is host-qualified provenance for a Jobs worker operation.
// CallerOperationID is empty only for an ordinary GUI-created run.
type DAGGoalSource struct {
	RunID, TaskID, AttemptID, WorkOriginID      OpaqueID
	OperationID, PrincipalID                    OpaqueID
	CallerOperationID, CallerToolCallID         OpaqueID
	ParentConversationID, ParentStandingAgentID OpaqueID
	// RunGoalID and RunGoalRevision are the goal the run file recorded when its agent
	// submitted it (empty when the run was not goal-attributed). They are the durable
	// answer when the caller's operation no longer exists in process memory.
	RunGoalID       OpaqueID
	RunGoalRevision uint64
}

type DAGGoalSourceReader interface {
	ReadDAGGoalSource(context.Context, DAGWorkerIdentity) (DAGGoalSource, error)
}

type GoalExecutionSnapshot struct {
	OperationID  OpaqueID `json:"operation_id"`
	GoalID       OpaqueID `json:"goal_id"`
	GoalRevision uint64   `json:"goal_revision"`
	PrincipalID  OpaqueID `json:"principal_id"`
	// StandingAgentID is the standing agent that owns this goal's scope. For a
	// delegated invocation it can differ from the child invocation's target.
	StandingAgentID   OpaqueID  `json:"standing_agent_id"`
	ConversationID    OpaqueID  `json:"conversation_id"`
	WorkRole          string    `json:"work_role"`
	ParentOperationID OpaqueID  `json:"parent_operation_id,omitempty"`
	WorkOriginID      OpaqueID  `json:"work_origin_id,omitempty"`
	Spec              GoalSpec  `json:"spec"`
	CapturedAt        time.Time `json:"captured_at"`
	// ActivationReceipt is the immutable human create/resume command which
	// authorized this admitted revision, never a claim from inbox content.
	ActivationReceipt *GoalReceipt `json:"activation_receipt,omitempty"`
	// AgentAuthority is the goal's create-receipt authority when a standing
	// agent set the goal itself; every turn under it runs at its tier or narrower.
	AgentAuthority *GoalAgentAuthority `json:"agent_authority,omitempty"`
}

type GoalExecutionSnapshotAuthority interface {
	CaptureGoalExecution(context.Context, GoalExecutionCapture) (GoalExecutionCaptureReply, error)
	GoalExecutionForOperation(context.Context, OpaqueID) (GoalExecutionCaptureReply, error)
}

type GoalExecutionCaptureReply struct {
	Selected bool                  `json:"selected"`
	Reason   string                `json:"reason,omitempty"`
	Snapshot GoalExecutionSnapshot `json:"snapshot,omitempty"`
	// UnallocatedGoalIDs names the goals whose work this operation is, when
	// its usage cannot be given to one of them (Selected is false). Each such
	// goal records the operation's attempts as unallocated, so its accounting
	// reads partial instead of complete.
	UnallocatedGoalIDs []OpaqueID `json:"unallocated_goal_ids,omitempty"`
}
