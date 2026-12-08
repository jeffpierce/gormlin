package seam

import "context"

// A goal's child conversations are the conversations its delegated work runs
// in: a spawned child agent's, a Jobs worker's, and theirs in turn. The goal
// records each one the first time delegated work runs there. A turn that
// starts there later, by a wake or the operator, is still that goal's
// delegated work and counts against its budget.

// endedGoalReleasesHeldWork decides what becomes of a child conversation's
// held woken work when the goal holding it ends (stopped, or completed while
// out of budget). true keeps what the host did before goals held that work:
// it runs, outside the ended goal's budget, and the child conversation says
// why (GoalChildReleasedMessage). Whether it should run at all is Jeff's call
// (asked 2026-12-08); this is the one place that decides it: false keeps the
// work held after the goal ends.
const endedGoalReleasesHeldWork = true

// GoalEnded reports whether a goal in this state is finished for good.
func GoalEnded(state GoalState) bool {
	return state == GoalStopped || state == GoalCompleted
}

// GoalEndedReleasesHeldWork reports whether a goal that ended in this state
// lets the woken work it held in its child conversations run.
func GoalEndedReleasesHeldWork(state GoalState) bool {
	return GoalEnded(state) && endedGoalReleasesHeldWork
}

// GoalChildWorkHeld reports whether a goal in this state holds the woken turns
// of its child conversations: a paused goal and a goal out of budget hold them
// until it can run again. An ended goal holds them only where
// GoalEndedReleasesHeldWork says it does not let them go.
func GoalChildWorkHeld(state GoalState) bool {
	return state == GoalPaused || state == GoalBudgetExhausted || (GoalEnded(state) && !endedGoalReleasesHeldWork)
}

// GoalChildHeldMessage is what the child conversation shows while its woken
// work waits for the goal.
func GoalChildHeldMessage(state GoalState) string {
	switch {
	case state == GoalBudgetExhausted:
		return "Held: the goal that started this is out of budget. It picks up when the goal has budget again."
	case GoalEnded(state):
		return "Held: the goal that started this was " + string(state) + "."
	}
	return "Held: the goal that started this is " + string(state) + ". It picks up when the goal is resumed."
}

// GoalChildReleasedMessage is what the child conversation shows when the goal
// that held its woken work ended and let it run.
func GoalChildReleasedMessage(state GoalState) string {
	return "Released: the goal that started this was " + string(state) + ". The waiting work runs now and does not count toward that goal."
}

// GoalChildRelease is one goal handing back the child conversations whose
// woken work it held.
type GoalChildRelease struct {
	GoalID OpaqueID
	// State is the goal's state after the change that released them.
	State GoalState
	// Ended is true when the goal ended (GoalEndedReleasesHeldWork): the work
	// runs outside its budget and each conversation is told why. Otherwise
	// the goal can run again and the work counts against it as before.
	Ended bool
	// ReceiptID is the goal command receipt that ended it, when Ended.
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
	// OnGoalChildConversationsReleased adds what is called, off the goal's
	// lock, with the conversations a goal held once it lets their work go.
	OnGoalChildConversationsReleased(func(GoalChildRelease))
}

// GoalUsageUnallocatedWriter records a usage attempt that is a goal's work
// but cannot be counted in its budgets, so the goal's accounting reads partial.
type GoalUsageUnallocatedWriter interface {
	RecordUnallocatedUsageAttempt(ctx context.Context, goalID, attempt OpaqueID, reason string) error
}
