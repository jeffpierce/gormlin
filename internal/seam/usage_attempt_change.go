package seam

import "context"

// UsageAttemptChangeObserver runs after a canonical attempt projection commit.
// Its failure never changes whether that usage write was committed.
type UsageAttemptChangeObserver func(context.Context, OpaqueID) error

type GoalCompletionAccountingRef struct {
	PrincipalID        OpaqueID `json:"principal_id"`
	GoalID             OpaqueID `json:"goal_id"`
	ReceiptID          OpaqueID `json:"receipt_id"`
	CompletionRevision uint64   `json:"completion_revision"`
	MembershipRevision uint64   `json:"membership_revision"`
}

type GoalAccountingRecoveryTarget struct {
	PrincipalID OpaqueID `json:"principal_id"`
	GoalID      OpaqueID `json:"goal_id"`
}

type GoalAccountingRecoveryPage struct {
	Goals      []GoalAccountingRecoveryTarget `json:"goals"`
	NextCursor string                         `json:"next_cursor,omitempty"`
}
