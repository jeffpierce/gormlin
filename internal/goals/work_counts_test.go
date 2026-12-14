package goals

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalWorkCounts is what the tests read of a goal's own attribution records.
type goalWorkCounts struct {
	Memberships uint64
	Unallocated uint64
}

// ReadGoalWorkEvidence counts the goal's usage memberships and unallocated
// attempts, including ones not yet flushed to disk.
func (s *Store) ReadGoalWorkEvidence(_ context.Context, _ seam.OpaqueID, goalID seam.OpaqueID) (goalWorkCounts, error) {
	g, err := s.load(goalID)
	if err != nil {
		return goalWorkCounts{}, err
	}
	return goalWorkCounts{Memberships: uint64(len(g.body.Memberships)), Unallocated: uint64(len(g.body.Unallocated))}, nil
}
