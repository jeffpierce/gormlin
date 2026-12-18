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
	b := s.attempts
	b.mu.RLock()
	ids := b.byOperation[operation]
	result := make([]seam.UsageAttemptView, len(ids))
	for i, id := range ids {
		result[i] = b.attempts[id].view
	}
	b.mu.RUnlock()
	// Stored views are frozen, so detach outside the lock.
	for i := range result {
		result[i] = cloneUsageData(result[i])
	}
	if len(result) > 1 {
		sort.Slice(result, func(i, j int) bool { return result[i].Attribution.AttemptID < result[j].Attribution.AttemptID })
	}
	return result, nil
}
