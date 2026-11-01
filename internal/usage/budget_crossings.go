package usage

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crossingKey names one threshold of one conversation.
type crossingKey struct {
	conversation seam.OpaqueID
	percent      int
}

// crossingRecord is where a threshold was passed: the request's time and the
// conversation's total at that request, under the budget in force then.
type crossingRecord struct {
	at     time.Time
	tokens int64
	budget int64
}

// seedCrossings finds, for every threshold seedAnnounced marked as crossed, the
// request line of the log that passed it, so the alert for that crossing is the
// same after a restart. Lines are taken in the order they finished. b.mu is held.
func (s *Store) seedCrossings(budget int64) int {
	lines := s.attempts.matching(func(*attemptState) bool { return true })
	at := func(v seam.UsageAttemptView) time.Time {
		if v.FinishedAt != nil {
			return *v.FinishedAt
		}
		return v.Attribution.AdmittedAt
	}
	sort.Slice(lines, func(i, j int) bool {
		a, b := at(lines[i].view), at(lines[j].view)
		if !a.Equal(b) {
			return a.Before(b)
		}
		return lines[i].view.Attribution.AttemptID < lines[j].view.Attribution.AttemptID
	})
	b := s.budget
	b.crossings = map[crossingKey]crossingRecord{}
	totals := map[seam.OpaqueID]int64{}
	for _, line := range lines {
		conversation := line.view.Attribution.ConversationID
		if _, ok := b.tokens[conversation]; !ok {
			continue
		}
		totals[conversation] += lineTokens(line.view.Counters)
		for i, percent := range budgetThresholds {
			key := crossingKey{conversation, percent}
			if _, done := b.crossings[key]; !done && b.announced[conversation][i] && totals[conversation] >= budget*int64(percent)/100 {
				b.crossings[key] = crossingRecord{at: at(line.view).UTC(), tokens: totals[conversation], budget: budget}
			}
		}
	}
	return len(b.crossings)
}

// SessionBudgetCrossings lists the thresholds that conversations are past under
// the budget in force. It is derived from the usage log's totals, so a crossing
// is listed the same before and after a restart, and a threshold the total has
// fallen below (budget raised) is no longer listed.
func (s *Store) SessionBudgetCrossings(_ context.Context) []BudgetCrossing {
	b := s.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BudgetCrossing
	for key, rec := range b.crossings {
		flags, ok := b.announced[key.conversation]
		if !ok {
			continue
		}
		for i, percent := range budgetThresholds {
			if percent == key.percent && flags[i] {
				out = append(out, BudgetCrossing{Conversation: key.conversation, Percent: percent, Tokens: rec.tokens, Budget: rec.budget, At: rec.at})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Conversation != out[j].Conversation {
			return out[i].Conversation < out[j].Conversation
		}
		return out[i].Percent < out[j].Percent
	})
	return out
}
