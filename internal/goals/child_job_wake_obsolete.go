package goals

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildWakeObsoleteCauseCode marks, on a child-job wake's decision, the recovery record the runtime writes when
// it finishes that wake as obsolete (goalruntime child_job_wake_obsolete.go). PendingChildJobWakes no longer
// lists a finished wake whose decision carries it or any other superseded record.
const ChildWakeObsoleteCauseCode = "child_wake_obsolete"

// ChildWakeObsolescence says why a child-job wake's continuation decision can no longer be delivered: the goal
// has already moved past it. Later names the goal's latest decision when one follows this one.
type ChildWakeObsolescence struct {
	Cause        string
	Later        seam.OpaqueID
	LaterOutcome string
	LaterChat    seam.OpaqueID
	// Recorded is true when the decision already carries a superseded record (Resume's, or the one written when
	// its inbox item ended unadmitted, inbox_binding_end.go): the runtime finishes the wake without a second one.
	Recorded bool
}

// ChildWakeObsolete reports whether the goal moved past the child-job wake decision: a later decision was
// appended after it (the goal's turn ended, a Resume or the Resume a move sends bound a fresh continuation, a
// boot recorded its restart), or Resume recorded the decision superseded. Either way the wake can never be
// restored: RestoreChildJobWakeBinding binds only the goal's latest decision.
func (s *Store) ChildWakeObsolete(ctx context.Context, goalID, decisionID seam.OpaqueID) (ChildWakeObsolescence, bool, error) {
	if err := ctx.Err(); err != nil {
		return ChildWakeObsolescence{}, false, err
	}
	g, err := s.load(goalID)
	if err != nil {
		return ChildWakeObsolescence{}, false, err
	}
	i := decisionIndex(g, decisionID)
	if i < 0 {
		return ChildWakeObsolescence{}, false, fmt.Errorf("goals: goal %s has no continuation decision %s", goalID, decisionID)
	}
	recorded := hasSupersededRecovery(g, decisionID)
	if last := len(g.body.Decisions) - 1; i < last {
		later := g.body.Decisions[last]
		return ChildWakeObsolescence{Cause: "later_goal_boundary", Later: later.DecisionID, LaterOutcome: later.Outcome,
			LaterChat: later.Target.Current.ConversationID, Recorded: recorded}, true, nil
	}
	if recorded {
		return ChildWakeObsolescence{Cause: "superseded_by_resume", Recorded: true}, true, nil
	}
	return ChildWakeObsolescence{}, false, nil
}

// SettleChildJobWake ends a child-job wake that must not be delivered: the goal was stopped or completed, a turn
// already took the wake, or, before any decision was made for the job, the goal moved past the boundary it waited
// at. It is judged and saved under the goal's lock, so a settled wake is never listed again and is logged once.
func (s *Store) SettleChildJobWake(ctx context.Context, goalID seam.OpaqueID, target seam.JobTarget) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cause, from := "", ""
	err := s.mutate(goalID, func(g *goal) error {
		i := childIndex(g, target.JobID)
		if i < 0 || g.body.Children[i].JobAttemptID != target.JobAttemptID || g.body.Children[i].JobWake == nil {
			return fmt.Errorf("goal child wake identity or disposition unavailable")
		}
		c := &g.body.Children[i]
		decided := false
		for _, d := range g.body.Decisions {
			if d.BoundaryCommandID == target.JobID {
				decided = true
				if d.Admission != nil {
					cause = "wake_already_admitted"
				}
			}
		}
		switch {
		case goalEnded(g):
			cause = "goal_" + string(g.body.State)
		case !decided && g.body.State == seam.GoalActive:
			cause = childWakePassed(g, c)
		}
		if cause == "" {
			return errNothingToSave
		}
		from = c.JobWake.State
		c.JobWake.State, c.JobWake.Reason = "not_required", cause
		return nil
	})
	if err == errNothingToSave {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.logSettledChildWake(goalID, target, from, cause)
	return true, nil
}

func (s *Store) logSettledChildWake(goalID seam.OpaqueID, target seam.JobTarget, from, cause string) {
	s.logEvent("goal child wake settled", "receipt", true, "goal_id", goalID, "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
		"from_wake_state", from, "cause", cause, "effect", "no wake is delivered for this job's end")
}

// refuseOvertakenChildWake is asked under the goal's lock where a child job's decision would be saved: a Resume or a
// turn may have decided since StartChildJobWake looked, and one job's end then gets no second continuation. It
// settles the wake in the same save, because a wake finished without a decision keeps every goal's wakes from being
// read (PendingChildJobWakes).
func (s *Store) refuseOvertakenChildWake(g *goal, boundary seam.OpaqueID) (refused bool, err error) {
	i := childIndex(g, boundary)
	if i < 0 || g.body.State != seam.GoalActive {
		return false, nil
	}
	c := &g.body.Children[i]
	if c.Kind != childKindJob || c.JobWake == nil {
		return false, nil
	}
	cause, from := childWakePassed(g, c), c.JobWake.State
	if cause == "" {
		return false, nil
	}
	c.JobWake.State, c.JobWake.Reason = "not_required", cause
	if err = s.save(g); err != nil {
		return true, err
	}
	s.logSettledChildWake(g.id(), seam.JobTarget{JobID: c.WorkOriginID, JobAttemptID: c.JobAttemptID}, from, cause)
	return true, nil
}

// goalEnded reports a stopped or completed goal: neither state can be resumed.
func goalEnded(g *goal) bool {
	return g.body.State == seam.GoalStopped || g.body.State == seam.GoalCompleted
}

// childWakePassed says why an active goal no longer waits for this child's end, "" while it does. A decision made
// at a later revision than the job's end came from a turn that already saw the job ended, even when that turn left
// the goal waiting on other work.
func childWakePassed(g *goal, c *childRecord) string {
	if waits, why := childJobWake(g); !waits {
		return why
	}
	if g.body.Decisions[len(g.body.Decisions)-1].GoalRevision > c.JobWake.GoalRevision {
		return "later_goal_boundary"
	}
	return ""
}
