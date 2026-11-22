package seam

import (
	"context"
	"time"
)

// GoalChildAttributionCandidate is a goal-owner projection of an already
// committed child-origin link. It is discovery input, not proof of execution.
type GoalChildAttributionCandidate struct {
	GoalID              OpaqueID `json:"goal_id"`
	GoalRevision        uint64   `json:"goal_revision"`
	PrincipalID         OpaqueID `json:"principal_id"`
	StandingAgentID     OpaqueID `json:"standing_agent_id"`
	WorkOriginID        OpaqueID `json:"work_origin_id"`
	ParentOperationID   OpaqueID `json:"parent_operation_id"`
	ParentWorkOriginID  OpaqueID `json:"parent_work_origin_id,omitempty"`
	ParentWorkRole      string   `json:"parent_work_role,omitempty"`
	ParentSnapshotFound bool     `json:"parent_snapshot_found"`
	ParentSnapshotValid bool     `json:"parent_snapshot_valid"`
}

type GoalChildAttributionPage struct {
	Candidates []GoalChildAttributionCandidate `json:"candidates"`
	NextCursor string                          `json:"next_cursor,omitempty"`
}

// GoalChildWorkSource contains only exact, validated execution identity. The
// canonical conversation reader validates the full immutable records first.
type GoalChildWorkSource struct {
	WorkOriginID            OpaqueID               `json:"work_origin_id"`
	ParentOperationID       OpaqueID               `json:"parent_operation_id"`
	ParentWorkOriginID      OpaqueID               `json:"parent_work_origin_id,omitempty"`
	OperationID             OpaqueID               `json:"operation_id"`
	PrincipalID             OpaqueID               `json:"principal_id"`
	ProducerStandingAgentID OpaqueID               `json:"producer_standing_agent_id"`
	ConversationID          OpaqueID               `json:"conversation_id"`
	Target                  ConversationCoordinate `json:"target"`
	OriginKind              string                 `json:"origin_kind"`
}

type GoalChildAttributionSourceReader interface {
	ReadGoalChildAttributionSource(context.Context, OpaqueID, OpaqueID) (GoalChildWorkSource, error)
}

type GoalUsageAttributionRepair struct {
	Candidate   GoalChildAttributionCandidate `json:"candidate"`
	Source      GoalChildWorkSource           `json:"source"`
	AttemptID   OpaqueID                      `json:"attempt_id"`
	Disposition string                        `json:"disposition"`
	Cause       string                        `json:"cause,omitempty"`
	ObservedAt  time.Time                     `json:"observed_at"`
}

type GoalChildAttributionRecovery interface {
	GoalChildAttributionRecoveryPage(context.Context, string, int) (GoalChildAttributionPage, error)
	RecordGoalUsageAttributionRepair(context.Context, GoalUsageAttributionRepair) (bool, error)
	// RecordGoalUsageAttributionRepairs records several repairs of one goal with a single write of its file; the result says per repair whether it changed accounting.
	RecordGoalUsageAttributionRepairs(context.Context, []GoalUsageAttributionRepair) ([]bool, error)
}

type UsageAttemptsByOperationReader interface {
	AttemptsByOperation(context.Context, OpaqueID) ([]UsageAttemptView, error)
}
