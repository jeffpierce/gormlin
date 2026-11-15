package seam

import "context"

// UsageContextPoolBudgetReader captures one coherent policy view for exact
// pool members. Results retain input order and never admit work.
type UsageContextPoolBudgetReader interface {
	ReadContextPoolBudgets(context.Context, OpaqueID, []RouteModelIntent) (ContextPoolBudgetRead, error)
}

type ContextPoolBudgetRead struct {
	Snapshots      []ContextBudgetSnapshot
	OwnerRevision  uint64
	ChoiceRevision int64
	Coordinate     ConversationCoordinate
}

// ConversationWindowChoiceRevisionReader reads the choice and the revision of
// its shared model-choice fact in one operation.
type ConversationWindowChoiceRevisionReader interface {
	ReadConversationWindowChoiceRevision(context.Context, OpaqueID) (string, int64, error)
}
