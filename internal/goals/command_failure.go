package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordCommandContinuationFailure blocks a goal whose create or resume was
// saved but whose host kickoff then failed. A later explicit resume is never
// prevented by it.
func (s *Store) RecordCommandContinuationFailure(ctx context.Context, receipt seam.GoalReceipt, cause string) error {
	if receipt.ReceiptID == "" || receipt.CommandID == "" || receipt.GoalID == "" || cause == "" {
		return fmt.Errorf("goals: saved command receipt and continuation failure required")
	}
	blocked := false
	err := s.mutate(receipt.GoalID, func(g *goal) error {
		var original *seam.GoalReceipt
		recorded := false
		for i := range g.body.Receipts {
			r := &g.body.Receipts[i]
			if r.CommandID == receipt.CommandID && r.ReceiptID == receipt.ReceiptID {
				original = r
			}
			recorded = recorded || (r.SourceCommand == receipt.CommandID && r.Action == seam.GoalBoundaryAction)
		}
		if original == nil {
			return fmt.Errorf("goals: goal %s has no saved receipt %s", receipt.GoalID, receipt.ReceiptID)
		}
		if original.Action != seam.GoalCreate && original.Action != seam.GoalResume {
			return fmt.Errorf("goals: continuation failure requires a saved create or resume")
		}
		// The effect result belongs to the saved command's revision, not a
		// later Resume, Stop, edit or operation that has since taken ownership.
		if recorded || g.body.State != seam.GoalActive || g.revision() != original.Revision {
			return errNothingToSave
		}
		at := time.Now().UTC()
		obs := seam.GoalContinuationObservation{GoalID: receipt.GoalID, GoalRevision: g.revision(), BoundaryCommandID: receipt.CommandID, ObservedAt: at}
		recordBoundaryState(g, obs, seam.GoalContinuationDecision{GoalID: receipt.GoalID, GoalRevision: g.revision(), RecordedAt: at},
			seam.GoalBlocked, &seam.GoalBlocker{Kind: "continuation_failed", Cause: cause})
		blocked = true
		return nil
	})
	if err != nil && err != errNothingToSave {
		return err
	}
	if blocked {
		s.log.Warn("goal command continuation failed", "module", "goals", "goal_id", receipt.GoalID,
			"command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID, "state", seam.GoalBlocked, "cause_type", "continuation_failed", "effect", "goal blocked until the operator resumes it")
	}
	return nil
}
