package goals

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only an ended goal's attributed children are left out of recovery; a goal
// that can still run work offers every child, and an unsettled repair does
// not settle a child.
func TestOnlyEndedGoalsLeaveAttributedChildrenOutOfRecovery(t *testing.T) {
	// An attributed attempt is a membership that names its child origin; an unattributed repair does not settle a child.
	history := goalHistory{Memberships: []membershipRecord{{AttemptID: "a", OriginID: "attributed"}, {AttemptID: "b"}},
		Repairs: []seam.GoalUsageAttributionRepair{{Candidate: seam.GoalChildAttributionCandidate{WorkOriginID: "incomplete"}, Disposition: "incomplete"}}}
	for _, state := range []seam.GoalState{seam.GoalCompleted, seam.GoalStopped} {
		settled := settledAttributions(&goal{body: goalBody{State: state, goalHistory: history}})
		if !settled["attributed"] || settled["incomplete"] || settled["never seen"] {
			t.Fatalf("%s goal: settled = %v", state, settled)
		}
	}
	for _, state := range []seam.GoalState{seam.GoalActive, seam.GoalPaused, seam.GoalBlocked} {
		if settled := settledAttributions(&goal{body: goalBody{State: state, goalHistory: history}}); settled["attributed"] {
			t.Fatalf("%s goal left an attributed child out of recovery", state)
		}
	}
}
