package usage

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ApplySessionBudget consumes the supplied committed snapshot. It must remain
// safe in the configuration authority's serial consumer dispatcher: no Read, opMu,
// attempts-book read, or arbitrary observer callback is permitted here.
func (s *Store) ApplySessionBudget(update seam.SessionBudgetUpdate) error {
	b := s.budget
	b.mu.Lock()
	if update.ConfigRevision < b.revision || update.ConfigRevision < b.failedRevision {
		b.mu.Unlock()
		return nil
	}
	cause := ""
	switch {
	case update.ConfigRevision == 0:
		cause = "configuration revision is missing"
	case update.BudgetTokens < 0:
		cause = "budget is negative"
	case update.ObservedAt.IsZero():
		cause = "publication time is missing"
	case b.initialized && update.ConfigRevision == b.revision && update.BudgetTokens != b.budget:
		cause = "same configuration revision carries a different budget"
	}
	if cause != "" {
		b.failure = fmt.Errorf("%w: %s", errSessionBudgetUnavailable, cause)
		err := b.failure
		// Fence any delayed old update after a malformed newer committed update.
		if update.ConfigRevision > b.failedRevision {
			b.failedRevision = update.ConfigRevision
		}
		b.mu.Unlock()
		s.log.Error("usage: session budget reconciliation failed", "module", "usage", "receipt", true,
			"config_revision", update.ConfigRevision, "budget", update.BudgetTokens, "cause", cause,
			"effect", "session budget reads are unavailable and old crossings are not current")
		s.budgetChanged()
		return err
	}
	if b.initialized && b.failure == nil && update.BudgetTokens == b.budget {
		if update.ConfigRevision > b.revision {
			b.revision, b.asOf = update.ConfigRevision, update.ObservedAt.UTC()
			for key, crossing := range b.crossings {
				crossing.ConfigRevision = b.revision
				b.crossings[key] = crossing
			}
		}
		b.mu.Unlock()
		return nil // unrelated config edits cannot replay threshold toasts
	}
	b.revision, b.budget = update.ConfigRevision, update.BudgetTokens
	b.failedRevision = 0
	b.initialized, b.failure = true, nil
	b.publish(update.ObservedAt.UTC())
	rows, crossings := len(b.rows), len(b.crossings)
	complete := b.replay.Complete
	b.mu.Unlock()
	s.log.Info("usage: session budget reconciled", "module", "usage", "receipt", true,
		"config_revision", update.ConfigRevision, "budget", update.BudgetTokens, "conversations", rows,
		"crossings", crossings, "replay_complete", complete, "decision", "published_before_invalidation",
		"effect", "current session standing and alerts changed; turns are not held")
	s.budgetChanged()
	return nil
}

// The projection is replaced while mu is held; readers cannot combine a new
// budget with old rows, replay coverage, crossing text, or revision.
func (b *budgetTotals) publish(at time.Time) {
	b.rows = make(map[seam.OpaqueID]seam.UsageSessionBudget, len(b.conversations))
	b.crossings = make(map[crossingKey]BudgetCrossing)
	for id := range b.conversations {
		b.publishConversation(id)
	}
	b.asOf = at
}

func (b *budgetTotals) publishConversation(id seam.OpaqueID) {
	evidence := b.conversations[id]
	row := evidence.project(id, b.budget, b.replay.Complete)
	b.rows[id] = row
	b.projectCrossings(id, evidence, row)
}
