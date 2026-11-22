package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lastDecisionInterruptedByHostShutdown reports whether the goal's latest
// boundary decision is the interruption a shutting-down process recorded.
func lastDecisionInterruptedByHostShutdown(g *goal) bool {
	n := len(g.body.Decisions)
	return n > 0 && g.body.Decisions[n-1].Outcome == seam.GoalBoundaryInterruptedByHostShutdown
}

// blockInterrupted blocks an active goal that no worker survived, with the
// interrupted kind and the given cause, as a system revision.
func blockInterrupted(g *goal, cause string) {
	g.body.State = seam.GoalBlocked
	g.body.Blocker = &seam.GoalBlocker{Kind: InterruptedBlockerKind, Cause: cause}
	appendSystemRevision(g, seam.GoalBlocked)
}

// restoreActive undoes a boot-time interrupted block, as a system revision.
func restoreActive(g *goal) {
	g.body.State = seam.GoalActive
	g.body.Blocker = nil
	appendSystemRevision(g, seam.GoalActive)
}

func appendSystemRevision(g *goal, state seam.GoalState) {
	at := time.Now().UTC()
	observed := g.revision()
	revision := g.commitRevision(at)
	g.body.Receipts = append(g.body.Receipts, seam.GoalReceipt{
		ReceiptID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID(), GoalID: g.id(),
		Revision: revision, State: state, Action: seam.GoalBoundaryAction,
		Actor: seam.GoalActorSystem, ObservedGoalRevision: observed, CreatedAt: at, Cancellation: "not_requested",
	})
}
