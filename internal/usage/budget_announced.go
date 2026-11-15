package usage

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Runs under opMu after durable append. No config read; final accounting is
// captured before any late native context observation can replace its evidence.
func (s *Store) budgetFinished(_ context.Context, v seam.UsageAttemptView) {
	b := s.budget
	b.mu.Lock()
	previous := make(map[int]bool)
	for _, percent := range budgetThresholds {
		_, previous[percent] = b.crossings[crossingKey{v.Attribution.ConversationID, percent}]
	}
	wasBound := b.replay.ConversationLimitReached
	kept := b.addFinalized(v)
	newlyBound := !wasBound && b.replay.ConversationLimitReached
	var crossed []BudgetCrossing
	if b.initialized && b.failure == nil {
		if newlyBound {
			b.publish(time.Now().UTC()) // replay incompleteness qualifies every row
		} else if kept {
			b.publishConversation(v.Attribution.ConversationID)
			b.asOf = time.Now().UTC()
		}
		for _, percent := range budgetThresholds {
			if crossing, ok := b.crossings[crossingKey{v.Attribution.ConversationID, percent}]; ok && !previous[percent] {
				crossing.Standing = cloneBudgetRow(crossing.Standing)
				crossed = append(crossed, crossing)
			}
		}
	}
	observe := b.observer
	b.mu.Unlock()
	if newlyBound {
		s.log.Warn("usage: session conversation bound reached", "module", "usage", "receipt", true,
			"bound", maxBudgetConversations, "conversation_id", v.Attribution.ConversationID,
			"effect", "all session standing is incomplete; omitted conversations are not zero usage")
	}
	// Publish before invalidate, including changed evidence with no new threshold.
	s.budgetChanged()
	for _, crossing := range crossed {
		s.log.Info("usage: session budget threshold crossed", "module", "usage", "receipt", true,
			"operation_id", v.Attribution.OperationID, "conversation_id", crossing.Conversation,
			"threshold", crossing.Percent, "tokens", crossing.Tokens, "budget", crossing.Budget,
			"basis", crossing.Basis, "config_revision", crossing.ConfigRevision)
		if observe != nil {
			observe(crossing)
		}
	}
}
