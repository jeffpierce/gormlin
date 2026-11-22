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
	// HostRestart marks a goal whose last turn the previous process's shutdown
	// cut off: it is due at once, not after the interval, and its turn is told
	// so. InterruptedOperationID is that turn; BootEpoch this process's boot.
	HostRestart            bool
	InterruptedOperationID seam.OpaqueID
	BootEpoch              seam.OpaqueID
	// Crash marks a HostRestart candidate whose previous process crashed
	// instead of shutting down: its one resume after a crash (crash_resume.go).
	Crash            bool
	CrashResumeCount int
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
		if claim, ok := hostInterrupted(g, s.started); ok {
			candidate := CheckInCandidate{GoalID: g.id(), PrincipalID: g.body.PrincipalID, IdleSince: claim.At,
				HostRestart: true, InterruptedOperationID: claim.OperationID, BootEpoch: s.epoch, Crash: claim.Crash}
			if g.body.CrashResume != nil {
				candidate.CrashResumeCount = g.body.CrashResume.Count
			}
			out = append(out, candidate)
			continue
		}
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

// NextCheckIn is the earliest moment an active goal parked on child work
// becomes due for a check-in under the same rule as DueCheckIns: its agent
// idle for interval. False when no goal is parked. A goal's decisions,
// memberships and state change only through its file's save, which raises
// Subscribe, so the moment is read again then.
func (s *Store) NextCheckIn(ctx context.Context, interval time.Duration) (time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return time.Time{}, false, err
	}
	var next time.Time
	for _, g := range goals {
		if claim, ok := hostInterrupted(g, s.started); ok {
			// Due at once: the moment is the interruption itself, already past.
			if next.IsZero() || claim.At.Before(next) {
				next = claim.At
			}
			continue
		}
		if idle, parked := parkedSince(g); parked {
			if at := idle.Add(interval); next.IsZero() || at.Before(next) {
				next = at
			}
		}
	}
	return next, !next.IsZero(), nil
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
