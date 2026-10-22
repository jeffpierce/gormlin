package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// InboxLifecycleCauseTx reports whether an exact, host-bound goal wake is still
// eligible for delivery. Conversation owns changing the pending inbox row.
func (s *Store) InboxLifecycleCauseTx(ctx context.Context, tx *ledger.WriteTx, item seam.InboxItem) (string, error) {
	if item.Origin != "goal" || item.EditedBy != "" {
		return "", nil
	}
	if tx == nil || !tx.BelongsTo(s.ledger) {
		return "", fmt.Errorf("goals: inbox lifecycle read requires its owning writer")
	}
	var goalID, principalID, standingID, state, originalJSON, decisionJSON string
	err := tx.QueryRow(ctx, `SELECT b.goal_id,g.principal_id,g.standing_agent_id,g.state,g.original_target_json,d.decision_json
		FROM goal_continuation_inbox_bindings b
		JOIN goals g ON g.goal_id=b.goal_id
		JOIN goal_continuation_decisions d ON d.decision_id=b.decision_id
		WHERE b.inbox_item_id=?`, string(item.ItemID)).Scan(&goalID, &principalID, &standingID, &state, &originalJSON, &decisionJSON)
	if err == sql.ErrNoRows {
		return "goal_lifecycle_binding_unavailable", nil
	}
	if err != nil {
		return "", err
	}
	var decision seam.GoalContinuationDecision
	if err = json.Unmarshal([]byte(decisionJSON), &decision); err != nil {
		return "", err
	}
	var original seam.ConversationCoordinate
	if err = json.Unmarshal([]byte(originalJSON), &original); err != nil {
		return "", err
	}
	principal, standing := seam.OpaqueID(principalID), seam.OpaqueID(standingID)
	if decision.GoalID != seam.OpaqueID(goalID) || decision.Target.PrincipalID != principal ||
		decision.Target.StandingAgentID != standing || decision.Target.Original != original {
		return "goal_lifecycle_binding_unavailable", nil
	}
	resolver, ok := s.resolver.(interface {
		ResolveGoalTargetTx(context.Context, *ledger.WriteTx, seam.OpaqueID, seam.OpaqueID, seam.ConversationCoordinate) (seam.GoalTarget, error)
	})
	if !ok {
		return "goal_lifecycle_binding_unavailable", nil
	}
	target, err := resolver.ResolveGoalTargetTx(ctx, tx, principal, standing, original)
	if err != nil || target.PrincipalID != principal || target.StandingAgentID != standing || target.Original != original || target.ChainState == "unavailable" {
		return "goal_lifecycle_binding_unavailable", nil
	}
	if !goalInboxConversationOnChain(item.ConversationID, standing, target) {
		return "goal_lifecycle_binding_unavailable", nil
	}
	switch seam.GoalState(state) {
	case seam.GoalActive:
		return "", nil
	case seam.GoalPaused, seam.GoalStopped, seam.GoalBlocked, seam.GoalBudgetExhausted, seam.GoalCompleted:
		return "goal_lifecycle_" + state, nil
	default:
		return "goal_lifecycle_unavailable", nil
	}
}

func goalInboxConversationOnChain(conversationID, standing seam.OpaqueID, target seam.GoalTarget) bool {
	if target.Original.ConversationID == conversationID && target.Original.StandingAgentID == standing {
		return true
	}
	for _, link := range target.SuccessorLinks {
		if link.Predecessor.StandingAgentID != standing || link.Successor.StandingAgentID != standing {
			return false
		}
		if link.Successor.ConversationID == conversationID {
			return true
		}
	}
	return false
}
