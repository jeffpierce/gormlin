package seam

import "time"

// SessionBudgetUpdate comes directly from a committed config Snapshot, not a
// nested config read. ObservedAt is the consumer's observation/publication time,
// not a claim about the durable config commit's timestamp.
type SessionBudgetUpdate struct {
	ConfigRevision uint64
	BudgetTokens   int64
	ObservedAt     time.Time
}

// SessionBudgetReconciler publishes coherent current standing under its budget
// lock only. It must not take usage.opMu, read config, or synchronously invoke
// arbitrary observers. Invalidation follows publication after releasing locks.
type SessionBudgetReconciler interface {
	ApplySessionBudget(SessionBudgetUpdate) error
}
