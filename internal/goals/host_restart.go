package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostInterrupted reports whether the goal is active and owed one
// continuation by this process's boot (epoch): its latest decision is the
// interruption a previous process's shutdown recorded (a boot epoch other
// than this one; boot_epoch.go), or a boot granted it its one resume after a
// crash and no decision has followed (crash_resume.go). The decision a
// continuation makes follows it and ends the claim, which is what makes the
// resume happen once. This process's own shutdown boundary is never claimed
// by this process.
func hostInterrupted(g *goal, epoch seam.OpaqueID) (restartClaim, bool) {
	n := len(g.body.Decisions)
	if g.body.State != seam.GoalActive {
		return restartClaim{OrderedBy: "goal_not_active"}, false
	}
	if n > 0 {
		if d := g.body.Decisions[n-1]; d.Outcome == seam.GoalBoundaryInterruptedByHostShutdown && d.BootEpoch != epoch {
			return restartClaim{At: d.RecordedAt, OperationID: d.BoundaryOperationID, OrderedBy: "boot_epoch"}, true
		}
	}
	return crashResumeOwed(g)
}

// BootEpoch names this process's boot, for the receipt of a goal it resumed.
func (s *Store) BootEpoch() seam.OpaqueID { return s.epoch }

// Record a clean boot's missing shutdown boundary so the existing restart
// check-in can claim it once. Old inbox items end with their process. The
// boundary is the previous process's, so it carries no boot epoch (the
// previous process's epoch is not known); `at` is for display only.
func recordOrderlyBootContinuation(g *goal, latest *seam.GoalContinuationDecision, at time.Time) {
	target := seam.GoalTarget{
		PrincipalID: g.body.PrincipalID, StandingAgentID: g.body.StandingAgentID,
		Original: g.body.Original, Current: g.body.Original,
		SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original",
	}
	var interrupted seam.OpaqueID
	if latest != nil {
		if latest.Target.Original.ConversationID != "" {
			target = latest.Target
		}
		if latest.Admission != nil {
			interrupted = latest.Admission.OperationID
		}
	}
	g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{
		DecisionID: seam.NewOpaqueID(), GoalID: g.id(), GoalRevision: g.revision(),
		Outcome: seam.GoalBoundaryInterruptedByHostShutdown, Reason: seam.GoalBoundaryReasonHostShutdown,
		BoundaryOperationID: interrupted, Target: target, BudgetObservations: []seam.GoalBudgetObservation{}, RecordedAt: at,
	})
}
