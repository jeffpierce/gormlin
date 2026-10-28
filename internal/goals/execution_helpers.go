package goals

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func canonicalAmbiguousGoalIDs(ids []seam.OpaqueID) ([]seam.OpaqueID, error) {
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			return nil, fmt.Errorf("goals: empty ambiguous continuation identity")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if len(out) == 1 {
		return nil, fmt.Errorf("goals: ambiguous continuation needs multiple distinct identities")
	}
	return out, nil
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
	target, err := s.resolver.ResolveGoalTarget(ctx, principal, standing, original)
	if err != nil {
		return seam.GoalTarget{}, err
	}
	if target.StandingAgentID != standing || target.Original != original || target.ChainState == "unavailable" {
		return seam.GoalTarget{}, fmt.Errorf("goals: resolved target provenance is not exact")
	}
	return target, nil
}
