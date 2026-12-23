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
// restored: RestoreChildJobWakeBinding binds only the goal's latest decision at the wake's own revision.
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
