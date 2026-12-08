package seam

import "context"

// A goal's child conversations are the conversations its delegated work runs
// in: a spawned child agent's, a Jobs worker's, and theirs in turn. The goal
// records each one the first time delegated work runs there. A turn that
// starts there later, by a wake or the operator, is still that goal's
// delegated work and counts against its budget.

// GoalChildWorkHeld reports whether a goal in this state holds the woken turns
// of its child conversations until it can run again: a paused goal and a goal
// out of budget do. Other states never hold a child's turn (a stopped or
// finished goal can never release one).
func GoalChildWorkHeld(state GoalState) bool {
	return state == GoalPaused || state == GoalBudgetExhausted
}

// GoalChildHeldMessage is what the child conversation shows while its woken
// work waits for the goal.
func GoalChildHeldMessage(state GoalState) string {
	if state == GoalBudgetExhausted {
		return "Held: the goal that started this is out of budget. It picks up when the goal has budget again."
	}
	return "Held: the goal that started this is " + string(state) + ". It picks up when the goal is resumed."
}

// GoalChildConversationHolds holds and releases the woken turns of goal child
// conversations.
type GoalChildConversationHolds interface {
	// HoldGoalChildConversation reports whether queued woken work in the
	// conversation waits for its goal. When held it is true, the goal
	// remembers the conversation and releases it when it can run again.
	HoldGoalChildConversation(ctx context.Context, conversationID OpaqueID) (goalID OpaqueID, state GoalState, held bool, err error)
	// OnGoalChildConversationsReleased adds what is called, off the goal's
	// lock, with the conversations a goal held once it can run again.
	OnGoalChildConversationsReleased(func(goalID OpaqueID, conversations []OpaqueID))
}

// GoalUsageUnallocatedWriter records a usage attempt that is a goal's work
// but cannot be counted in its budgets, so the goal's accounting reads partial.
type GoalUsageUnallocatedWriter interface {
	RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt OpaqueID, reason string) error
}
