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
		var best seam.ChildResultObservation
		for _, ref := range attempt.Results {
			obs := seam.ChildResultObservation{ResultID: ref.ResultID, ReceiptID: ref.ReceiptID, ResultSequence: ref.Sequence,
				Source: ref.Source, Outcome: ref.Outcome, ChildWorkOriginID: attempt.WorkOriginID, TaskTurn: &seam.TaskTurn{Turn: ref.Turn, Open: ref.Open}}
			active, err := s.effectiveSource(ctx, id, attempt.WorkOriginID, obs)
			if err != nil {
				return "", err
			}
			if active && preferredObservation(best, obs) {
				best = obs
			}
		}
		if best.ResultID != "" && string(best.Outcome) == string(attempt.State) {
			return best.ResultID, nil
		}
		break
	}
	return "", nil
}
