package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A continuation can save its decision in the successor it actually ran in.
func (s *Store) readRetainedWorkDecision(ctx context.Context, target, origin, command seam.OpaqueID) (seam.WorkAdmissionDecision, error) {
	var zero seam.WorkAdmissionDecision
	occurrence, err := s.readRetainedWorkCommand(ctx, target, command)
	if err == nil && !occurrence.Found {
		_, chain, scopeErr := s.retainedDecisionScope(ctx, seam.ConversationCoordinate{ConversationID: target})
		if scopeErr != nil {
			return zero, scopeErr
		}
		for _, link := range chain {
			occurrence, err = s.readRetainedWorkCommand(ctx, link.Successor.ConversationID, command)
			if err != nil || occurrence.Found {
				break
			}
		}
	}
	if err != nil {
		return zero, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_decision_history", "Gormlin could not read the work decision's conversation.")
	}
	if !occurrence.Found || occurrence.Decision == nil || occurrence.Decision.Decision.WorkOriginID != origin {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_unknown", "The work decision is not in its conversation's saved history.")
	}
	return occurrence.Decision.Decision, nil
}
