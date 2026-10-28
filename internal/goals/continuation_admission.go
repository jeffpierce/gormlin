package goals

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validJoinedOperationAdmission checks that an operation that joined an inbox
// item was started by an eligible control command of the same goal revision.
func (s *Store) validJoinedOperationAdmission(g *goal, d seam.GoalContinuationDecision, a seam.GoalContinuationAdmission) bool {
	if d.BoundaryCommandID != "" {
		for _, r := range g.body.Receipts {
			if r.CommandID == d.BoundaryCommandID {
				_, eligible := controlCommandKind(r)
				return r.GoalID == a.GoalID && r.Revision == a.GoalRevision && eligible
			}
		}
		return false
	}
	return s.validMultiGoalJoinAdmission(g, d, a)
}

// validMultiGoalJoinAdmission checks that the operation was selected as the
// multi-goal wake that named this goal.
func (s *Store) validMultiGoalJoinAdmission(g *goal, d seam.GoalContinuationDecision, a seam.GoalContinuationAdmission) bool {
	sel, ok := s.ops.selections[a.OperationID]
	if !ok {
		return false
	}
	if sel.Reason != "multiple_active_goals" || sel.WorkRole != "primary" || a.GoalRevision != d.GoalRevision ||
		sel.ConversationID != d.Target.Current.ConversationID || sel.StandingAgentID != d.Target.StandingAgentID {
		return false
	}
	if sel.StandingAgentID != g.body.StandingAgentID {
		return false
	}
	for _, id := range sel.ExplicitGoalIDs {
		if id == a.GoalID {
			return true
		}
	}
	return false
}
