package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Project the existing lifecycle source selection onto retained references.
// This read neither captures a source nor changes an attempt's observed state.
func (s *Store) readEffectiveResultID(ctx context.Context, q conversation.StoreBoundWorkInvocationReader, task seam.DAGTaskSnapshot) (seam.OpaqueID, error) {
	for _, attempt := range task.Attempts {
		if attempt.AttemptID != task.CurrentAttemptID {
			continue
		}
		best := seam.ChildResultObservation{}
		for _, ref := range attempt.Results {
			observation := seam.ChildResultObservation{ResultID: ref.ResultID, ReceiptID: ref.ReceiptID,
				ResultSequence: ref.Sequence, Source: ref.Source, Outcome: ref.Outcome, ChildWorkOriginID: attempt.WorkOriginID}
			qualified, err := s.qualifiesSourceTx(ctx, q, string(attempt.WorkOriginID), observation)
			if err != nil {
				return "", err
			}
			if !qualified {
				continue
			}
			effective, err := s.effectiveSourceTx(ctx, q, string(attempt.WorkOriginID), observation)
			if err != nil {
				return "", err
			}
			if effective && preferredObservation(best, observation) {
				best = observation
			}
		}
		if string(best.Outcome) == attempt.State {
			return best.ResultID, nil
		}
		return "", nil
	}
	return "", nil
}
