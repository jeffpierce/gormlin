package seam

import "context"

// GoalStopping is a child hold while Stop is in flight. It is never saved as a goal state.
const GoalStopping GoalState = "stopping"

// GoalChildWakeAuthority gates automatic child work and preserves its usage
// evidence across a restart.
type GoalChildWakeAuthority interface {
	GoalChildConversationGoals(OpaqueID) ([]OpaqueID, error)
	CheckGoalChildBudget(context.Context, []OpaqueID, OpaqueID, OpaqueID, string) error
	AttributeWokenChildUsage(context.Context, GoalExecutionSnapshot, OpaqueID) error
	RecordUnallocatedUsageAttempt(context.Context, OpaqueID, OpaqueID, string) error
}
