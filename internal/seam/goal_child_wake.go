package seam

import "context"

// GoalChildWakeAuthority gates automatic child work and preserves its usage
// evidence across a restart.
type GoalChildWakeAuthority interface {
	GoalChildConversationGoals(OpaqueID) ([]OpaqueID, error)
	CheckGoalChildBudget(context.Context, []OpaqueID, OpaqueID, OpaqueID, string) error
	AttributeWokenChildUsage(context.Context, GoalExecutionSnapshot, OpaqueID) error
	RecordUnallocatedUsageAttempt(context.Context, OpaqueID, OpaqueID, string) error
}
