package seam

import "context"

// A goal's child conversations are the conversations its delegated work runs
// in: a spawned child agent's, a Jobs worker's, and theirs in turn. The goal
// records each one the first time delegated work runs there. A turn that
// starts there later, by a wake or the operator, is still that goal's
// delegated work and counts against its budget.

// GoalEnded reports whether a goal in this state is finished for good.
func GoalEnded(state GoalState) bool {
	return state == GoalStopped || state == GoalCompleted
}

// GoalEndedReleasesHeldWork reports whether a goal that ended in this state
// lets the woken work it held in its child conversations run.
func GoalEndedReleasesHeldWork(state GoalState) bool {
	return state == GoalCompleted
}

// GoalChildWorkHeld reports whether a goal in this state holds the woken turns
// of its child conversations: a paused goal and a goal out of budget hold them
// until it can run again. Stop retains them in the inbox.
func GoalChildWorkHeld(state GoalState) bool {
	return state == GoalPaused || state == GoalBudgetExhausted || state == GoalStopped
}

// GoalChildHeldMessage is what the child conversation shows while its woken
// work waits for the goal.
func GoalChildHeldMessage(state GoalState) string {
	switch {
	case state == GoalBudgetExhausted:
		return "Held: the goal that started this is out of budget. It picks up when the goal has budget again."
	case state == GoalStopped:
		return "Held: the goal that started this was stopped. The waiting work stays in this inbox."
	case state == "":
		return "Held: the state of the goal that started this work could not be checked. The waiting work stays in this inbox."
	}
	return "Held: the goal that started this is " + string(state) + ". It picks up when the goal is resumed."
}

// GoalChildReleasedMessage is what the child conversation shows when the goal
// that held its woken work ended and let it run.
func GoalChildReleasedMessage(state GoalState) string {
	return "Released: the goal that started this was " + string(state) + ". The waiting work runs now and does not count toward that goal."
}

// GoalChildRelease asks the inbox to recheck a goal's held conversations
// after a goal transition, including Stop so it can post the retention note.
type GoalChildRelease struct {
	GoalID OpaqueID
	// State is the goal's state after the change that released them.
	State GoalState
	// Ended is true when the goal ended (GoalEndedReleasesHeldWork): the work
	// runs outside its budget and each conversation is told why. Otherwise
	// the goal can run again and the work counts against it as before.
	Ended bool
	// ReceiptID is the goal command receipt for a terminal transition.
	ReceiptID     OpaqueID
	Conversations []OpaqueID
}

// GoalChildConversationHolds holds and releases the woken turns of goal child
// conversations.
type GoalChildConversationHolds interface {
	// HoldGoalChildConversation reports whether queued woken work in the
	// conversation waits for its goal. When held it is true, the goal
	// remembers the conversation and releases it when it can run again.
	HoldGoalChildConversation(ctx context.Context, conversationID OpaqueID) (goalID OpaqueID, state GoalState, held bool, err error)
	// OnGoalChildConversationsReleased registers a callback, off the goal's
	// lock, to recheck held conversations after a goal transition.
	OnGoalChildConversationsReleased(func(GoalChildRelease)) func()
}

// GoalChildBudgetAuthority measures all owners of a woken conversation at
// admission and completion without advancing a parent's continuation.
type GoalChildBudgetAuthority interface {
	GoalChildConversationGoals(context.Context, OpaqueID) ([]OpaqueID, error)
	CheckGoalChildBudget(ctx context.Context, goals []OpaqueID, conversation, operation OpaqueID, boundary string) error
}

// GoalWokenChildUsageWriter records later child usage before provider handoff.
type GoalWokenChildUsageWriter interface {
	AttributeWokenChildUsage(context.Context, GoalExecutionSnapshot, OpaqueID) error
}

// GoalUsageUnallocatedWriter records a usage attempt that is a goal's work
// but cannot be counted in its budgets, so the goal's accounting reads partial.
type GoalUsageUnallocatedWriter interface {
	RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt OpaqueID, reason string) error
}
