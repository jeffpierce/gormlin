package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostInterrupted reports whether the goal is active and its latest decision
// is the interruption a previous process's shutdown recorded (before this
// process started), so one continuation is owed to it. The decision a
// continuation makes follows it and ends the claim, which is what makes the
// resume happen once.
func hostInterrupted(g *goal, bootedAt time.Time) (seam.GoalContinuationDecision, bool) {
	n := len(g.body.Decisions)
	if g.body.State != seam.GoalActive || n == 0 {
		return seam.GoalContinuationDecision{}, false
	}
	d := g.body.Decisions[n-1]
	if d.Outcome != seam.GoalBoundaryInterruptedByHostShutdown || !d.RecordedAt.Before(bootedAt) {
		return seam.GoalContinuationDecision{}, false
	}
	return d, true
}

// BootEpoch names this process's boot, for the receipt of a goal it resumed.
func (s *Store) BootEpoch() seam.OpaqueID { return s.epoch }
