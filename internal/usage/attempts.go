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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// One read lock captures the requested membership atomically without
	// cloning or scanning unrelated account history.
	s.attempts.mu.RLock()
	defer s.attempts.mu.RUnlock()
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	result := make([]seam.UsageAttemptView, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, duplicate := seen[id]; id == "" || duplicate {
			continue
		}
		seen[id] = struct{}{}
		if st, ok := s.attempts.attempts[id]; ok {
			result = append(result, cloneUsageData(st.view))
		}
	}
	return result, ctx.Err()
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
