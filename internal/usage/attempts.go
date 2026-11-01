package usage

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AttemptsByID reads the already-normalized per-attempt accounting projection.
// Unrequested and unresolved IDs are simply absent.
func (s *Store) AttemptsByID(ctx context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	result := make([]seam.UsageAttemptView, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if st, ok := s.attempts.get(id); ok {
			result = append(result, st.view)
		}
	}
	return result, nil
}

// AttemptsByOperation returns every attempt this process holds for exactly one
// operation, ordered by attempt id.
func (s *Store) AttemptsByOperation(ctx context.Context, operation seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if operation == "" {
		return nil, fmt.Errorf("usage: exact operation id required")
	}
	states := s.attempts.matching(func(st *attemptState) bool { return st.view.Attribution.OperationID == operation })
	sort.Slice(states, func(i, j int) bool {
		return states[i].view.Attribution.AttemptID < states[j].view.Attribution.AttemptID
	})
	return views(states), nil
}
