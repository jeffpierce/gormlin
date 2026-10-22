package seam

import "context"

// GoalSpecRevision is the immutable specification captured for one exact goal
// revision. SpecDigest is SHA-256 over the retained canonical spec_json bytes.
type GoalSpecRevision struct {
	GoalID     OpaqueID `json:"goal_id"`
	Revision   uint64   `json:"revision"`
	SpecDigest string   `json:"spec_digest"`
	Spec       GoalSpec `json:"spec"`
}

// GoalSpecRevisionReader never substitutes a goal's current spec for history.
type GoalSpecRevisionReader interface {
	ReadGoalSpecRevision(ctx context.Context, principal, goal OpaqueID, revision uint64) (GoalSpecRevision, error)
}

// GoalCompletionReceiptReader reads one retained completion receipt by exact
// host-minted identity under the caller's principal.
type GoalCompletionReceiptReader interface {
	CompletionReceipt(ctx context.Context, principal, goal, receipt OpaqueID) (GoalReceipt, error)
}
