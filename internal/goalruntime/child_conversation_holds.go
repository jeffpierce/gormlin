package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// HoldGoalChildConversation reports whether automatic work queued in a goal's
// child conversation waits for that goal (goals/child_conversation.go).
func (r *Runtime) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if r == nil || r.store == nil {
		return "", "", false, nil
	}
	return r.store.GoalChildConversationHold(ctx, conversation)
}

// SubscribeGoalWrites returns a signal raised after every goal file write.
// Every change of a goal's state is one, so a holder of work that waits for a
// goal rechecks it on this signal instead of on a clock.
func (r *Runtime) SubscribeGoalWrites() *statewatch.Signal {
	if r == nil || r.store == nil {
		return statewatch.NewSignal()
	}
	return r.store.Subscribe()
}
