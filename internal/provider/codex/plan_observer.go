package codex

import "context"

// PlanStep is one step of Codex's own plan in the host's terms: status is
// pending, in_progress or done.
type PlanStep struct {
	Text   string
	Status string
}

// planObserver receives each plan update Codex reports for a conversation. The
// host sets it once while it composes. It returns applied=true when the update
// became progress on the conversation's active goal; false means there was no
// goal for it, and the adapter then keeps the update visible as Codex's own
// plan output in that turn.
var planObserver func(ctx context.Context, conversationID string, steps []PlanStep) (applied bool, err error)

// SetPlanObserver installs the receiver of Codex plan updates.
func SetPlanObserver(observer func(ctx context.Context, conversationID string, steps []PlanStep) (bool, error)) {
	planObserver = observer
}
