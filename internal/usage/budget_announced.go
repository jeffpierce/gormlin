package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// announcedState records, per conversation, which thresholds are currently
// crossed and already warned about. The crossing is a function of the log's
// total and the budget in force: a threshold warns once when the total is at
// or above it and it is not announced, and is un-announced when the total
// falls below it (budget raised). A budget set or lowered later therefore warns
// on that conversation's next request, and a restart re-derives the flags from
// the log and the live budget at start instead of warning again.
type announcedState map[seam.OpaqueID][len(budgetThresholds)]bool

// seedAnnounced marks the thresholds each replayed conversation is already
// past under the budget in force at start. Called once the config source exists.
func (s *Store) seedAnnounced(ctx context.Context) {
	budget, err := s.sessionBudget(ctx)
	if err != nil {
		s.log.Warn("usage: session budget unreadable at start", "effect", "session budget thresholds already passed may be announced again", "module", "usage",
			"decision", "announced_not_seeded", "cause", err.Error())
		return
	}
	s.budget.mu.Lock()
	defer s.budget.mu.Unlock()
	s.budget.announced = announcedState{}
	if budget == 0 {
		return
	}
	for conversation, tokens := range s.budget.tokens {
		var flags [len(budgetThresholds)]bool
		for i, percent := range budgetThresholds {
			flags[i] = tokens >= budget*int64(percent)/100
		}
		s.budget.announced[conversation] = flags
	}
	crossings := s.seedCrossings(budget)
	s.log.Info("usage: session thresholds seeded from log", "module", "usage", "budget", budget,
		"conversations", len(s.budget.announced), "crossings_rebuilt", crossings, "decision", "already_crossed_not_rewarned")
}

// newlyCrossed returns the thresholds the conversation's total is now past and
// has not been announced for, and records them. Budget 0 clears the flags.
func (b *budgetTotals) newlyCrossed(conversation seam.OpaqueID, total, budget int64) []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.announced == nil {
		b.announced = announcedState{}
	}
	if budget == 0 {
		delete(b.announced, conversation)
		return nil
	}
	flags := b.announced[conversation]
	var crossed []int
	for i, percent := range budgetThresholds {
		if total < budget*int64(percent)/100 {
			flags[i] = false
		} else if !flags[i] {
			flags[i] = true
			crossed = append(crossed, percent)
		}
	}
	b.announced[conversation] = flags
	return crossed
}
