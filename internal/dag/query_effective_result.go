package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Project the existing lifecycle source selection onto retained references.
// This read neither captures a source nor changes an attempt's observed state.
// It talks to the conversation store, so callers must not hold the registry.
func (s *Store) effectiveResultID(ctx context.Context, id seam.WorkProducerIdentity, task seam.DAGTaskSnapshot) (seam.OpaqueID, error) {
	for _, attempt := range task.Attempts {
		if attempt.AttemptID != task.CurrentAttemptID {
			continue
		}
		if len(attempt.Results) == 0 || attempt.WorkOriginID == "" {
			return "", nil
		}
		best := seam.ChildResultObservation{}
		for _, ref := range attempt.Results {
			observation := seam.ChildResultObservation{ResultID: ref.ResultID, ReceiptID: ref.ReceiptID,
				ResultSequence: ref.Sequence, Source: ref.Source, Outcome: ref.Outcome, ChildWorkOriginID: attempt.WorkOriginID}
			qualified, err := s.qualifiesSource(ctx, id, attempt.WorkOriginID, observation)
			if err != nil {
				return "", err
			}
			if !qualified {
				continue
			}
			effective, err := s.effectiveSource(ctx, id, attempt.WorkOriginID, observation)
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

