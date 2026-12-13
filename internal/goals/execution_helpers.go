package goals

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// canonicalAmbiguousGoalIDs drops empty and repeated ids and sorts the rest.
func canonicalAmbiguousGoalIDs(ids []seam.OpaqueID) []seam.OpaqueID {
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sameOpaqueIDs(a, b []seam.OpaqueID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Store) resolveTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	if s.resolver == nil {
		return seam.GoalTarget{}, fmt.Errorf("goals: exact conversation target resolver unavailable")
	}
	return s.resolver.ResolveGoalTarget(ctx, principal, standing, original)
}
