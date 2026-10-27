package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GoalWorkEvidence is a scalar completeness check over the goal's own retained
// execution and attribution records. It carries no transcript data.
type GoalWorkEvidence struct {
	CreatedAt           time.Time
	Snapshots           uint64
	Memberships         uint64
	Unallocated         uint64
	ChildOrigins        uint64
	AttributionRepairs  uint64
	CompletionSnapshots uint64
	Selections          uint64
}

func (s *Store) ReadGoalWorkEvidence(ctx context.Context, principal, goalID seam.OpaqueID) (GoalWorkEvidence, error) {
	var out GoalWorkEvidence
	if s == nil || s.ledger == nil || principal == "" || goalID == "" {
		return out, fmt.Errorf("goals: exact work evidence scope required")
	}
	g, err := s.load(goalID)
	if err != nil {
		return out, err
	}
	if g.body.PrincipalID != principal {
		return out, fmt.Errorf("goals: work evidence principal mismatch")
	}
	out.CreatedAt = g.job.CreatedAt
	out.Memberships = uint64(len(g.body.Memberships))
	out.Unallocated = uint64(len(g.body.Unallocated))
	out.ChildOrigins = uint64(len(g.body.Children))
	out.AttributionRepairs = uint64(len(g.body.Repairs))
	out.CompletionSnapshots = uint64(len(g.body.Accounting))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, snap := range s.ops.snapshots {
		if snap.GoalID == goalID {
			out.Snapshots++
		}
	}
	for _, sel := range s.ops.selections {
		if sel.PrincipalID != principal {
			continue
		}
		if sel.ExplicitGoalID == goalID {
			out.Selections++
			continue
		}
		for _, id := range sel.ExplicitGoalIDs {
			if id == goalID {
				out.Selections++
				break
			}
		}
	}
	return out, nil
}
