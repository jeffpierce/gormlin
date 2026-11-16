package goals

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CheckInCandidate is an active goal parked on work that has not reported,
// whose agent has made no request since IdleSince.
type CheckInCandidate struct {
	GoalID      seam.OpaqueID
	PrincipalID seam.OpaqueID
	IdleSince   time.Time
	Outstanding int
}

// DueCheckIns lists the active goals whose latest boundary parked them on
// child work and whose agent has been idle for at least the interval. A goal
// with a turn in flight, a continuation admitted, or a state other than
// active is never listed: its own next boundary decides.
func (s *Store) DueCheckIns(ctx context.Context, now time.Time, interval time.Duration) ([]CheckInCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	var out []CheckInCandidate
	for _, g := range goals {
		idle, parked := parkedSince(g)
		if !parked || now.Sub(idle) < interval {
			continue
		}
		n := len(g.body.Decisions)
		out = append(out, CheckInCandidate{GoalID: g.id(), PrincipalID: g.body.PrincipalID, IdleSince: idle,
			Outstanding: outstandingChildCount(g) + len(g.body.Decisions[n-1].OutstandingDAGRuns)})
	}
	return out, nil
}

// parkedSince reports whether the goal is active with its latest boundary
// waiting on child work, and since when its own agent has been idle: the later
// of that boundary and the agent's last request under the goal.
func parkedSince(g *goal) (time.Time, bool) {
	n := len(g.body.Decisions)
	if g.body.State != seam.GoalActive || n == 0 || g.body.Decisions[n-1].Outcome != seam.GoalBoundaryAwaitChildren {
		return time.Time{}, false
	}
	idle := g.body.Decisions[n-1].RecordedAt
	for i := len(g.body.Memberships) - 1; i >= 0; i-- {
		if m := g.body.Memberships[i]; m.WorkRole == "primary" {
			if m.LinkedAt.After(idle) {
				idle = m.LinkedAt
			}
			break
		}
	}
	return idle, true
}
