package goals

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal's receipts and continuation decisions are appended to its one goal
// file under that goal's lock. Every receipt commits a new goal revision
// (commitRevision) and every decision records the goal revision it was made
// at, so revision numbers give their append order exactly. Wall-clock stamps
// (RecordedAt, CreatedAt) do not: the host clock steps backwards (NTP
// correction, wake from sleep, WSL), and a decision written before a Resume
// can carry a later time than the Resume. The stamps are for display and logs.

// decisionFollowsReceipt reports whether decision d was appended after
// receipt r: a decision made once r was saved sees at least r's revision.
func decisionFollowsReceipt(d seam.GoalContinuationDecision, r seam.GoalReceipt) bool {
	return d.GoalRevision >= r.Revision
}

// resumeOrderAttrs says how a Resume was ordered against the goal's decision
// at index i (by goal revision), and whether the wall clock would have said
// otherwise.
func resumeOrderAttrs(g *goal, receipt seam.GoalReceipt, i int) []any {
	attrs := []any{"goal_id", g.id(), "command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID, "resume_revision", receipt.Revision,
		"goal_revision", g.revision(), "state", g.body.State, "decision_count", len(g.body.Decisions), "ordered_by", "goal_revision"}
	if i < 0 || i >= len(g.body.Decisions) {
		return append(attrs, "order", "no_decision")
	}
	d := g.body.Decisions[i]
	after := decisionFollowsReceipt(d, receipt)
	order := "decision_before_resume"
	if after {
		order = "decision_after_resume"
	}
	return append(attrs, "order", order, "decision_id", d.DecisionID, "decision_index", i, "decision_goal_revision", d.GoalRevision,
		"decision_outcome", d.Outcome, "decision_recorded_at", stamp(d.RecordedAt), "resume_created_at", stamp(receipt.CreatedAt),
		"wall_clock_disagrees", after == d.RecordedAt.Before(receipt.CreatedAt))
}

// logResumeOrder is the receipt of ResumeRecoveryCandidate: which decision the
// Resume was ordered against, how, and what the Resume does next.
func (s *Store) logResumeOrder(g *goal, receipt seam.GoalReceipt, d *seam.GoalContinuationDecision, err error) {
	attrs := resumeOrderAttrs(g, receipt, len(g.body.Decisions)-1)
	switch {
	case errors.Is(err, ErrContinuationInactive):
		effect := "a later boundary owns the next step; this Resume starts nothing"
		if g.body.State != seam.GoalActive {
			effect = "the goal is no longer active; this Resume starts nothing"
		}
		attrs = append(attrs, "cause", err.Error(), "effect", effect)
	case err != nil:
		attrs = append(attrs, "cause", err.Error(), "effect", "resume refused")
	case d != nil:
		attrs = append(attrs, "candidate_decision_id", d.DecisionID, "effect", "the saved continuation is reconciled before anything new starts")
	default:
		attrs = append(attrs, "effect", "no saved continuation to reconcile; Resume binds a fresh continuation")
	}
	s.logEvent("goal resume ordered against latest decision", attrs...)
}
