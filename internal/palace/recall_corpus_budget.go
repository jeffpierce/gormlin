package palace

// recall_corpus_budget.go — the byte bound on retained recall corpora
// (engine_review follow-up 2, gormlin_bugs:580).
//
// The slot bound alone let six explicit recalls in different modes over a
// 30,000-memory database hold about 1 GB of heap. Retained corpora together
// now stay within recallCorpusBudgetBytes, or within the largest single corpus
// when that is bigger: one corpus is always kept, because without it every
// recall and whiff of a database that size rebuilds for seconds. 512 MiB holds
// every routed database of an ordinary profile (six warmed databases measured
// about 56 MB) plus one Pokedex-sized corpus (426 MB measured at 30,000
// memories). The measure is the corpus's own approx_bytes
// (recall_corpus_footprint.go), which also counts the pool's text and vectors
// a published engine may share, so the bound errs toward holding less.
//
// A put first drops the same selection's corpora built under an older
// embedding configuration revision (they can never answer again), then, past
// the bound, the least recently used corpora. Each eviction is one DEBUG.
// Evicting a corpus used in the last recallCorpusInUse means a recall will
// rebuild it soon: those are a streak, WARN on its 3rd or once it has lasted
// 30 s, and one INFO once 30 s pass without one (the store-lock watch's rule).

import (
	"log/slog"
	"time"
)

const (
	recallCorpusBudgetBytes int64 = 512 << 20
	recallCorpusInUse             = 30 * time.Second
	recallEvictStreakHolds        = 3
	recallEvictStreakWindow       = 30 * time.Second
)

type recallCorpusEviction struct {
	slot  recallCorpusSlot
	held  recallCorpusHeld
	cause string
}

// recallEvictStreak counts evictions of corpora still in use.
type recallEvictStreak struct {
	count         int
	started, last time.Time
	evictedBytes  int64
	warned        bool
}

func (c *recallCorpusShared) budgetBytes(largest int64) int64 {
	budget := c.budget
	if budget <= 0 {
		budget = recallCorpusBudgetBytes
	}
	if largest > budget {
		return largest
	}
	return budget
}

// evictForLocked makes room for keep, the slot just put: older configuration
// revisions of its selection first, then least recently used slots while the
// retained bytes pass the budget.
func (c *recallCorpusShared) evictForLocked(keep recallCorpusSlot) []recallCorpusEviction {
	var out []recallCorpusEviction
	largest := int64(0)
	for s, h := range c.slots {
		if s != keep && s.database == keep.database && s.archive == keep.archive && s.intent == keep.intent &&
			s.cohort == keep.cohort && s.revision < keep.revision {
			out = append(out, recallCorpusEviction{slot: s, held: h, cause: "older_config_revision"})
			delete(c.slots, s)
			continue
		}
		if h.bytes > largest {
			largest = h.bytes
		}
	}
	budget := c.budgetBytes(largest)
	for c.retainedLocked() > budget {
		victim, found := c.leastRecentLocked(keep)
		if !found {
			break
		}
		out = append(out, recallCorpusEviction{slot: victim, held: c.slots[victim], cause: "byte_budget"})
		delete(c.slots, victim)
	}
	return out
}

func (c *recallCorpusShared) leastRecentLocked(except recallCorpusSlot) (recallCorpusSlot, bool) {
	var victim recallCorpusSlot
	found := false
	for s, h := range c.slots {
		if s != except && (!found || h.used < c.slots[victim].used) {
			victim, found = s, true
		}
	}
	return victim, found
}

// logEvictions writes one DEBUG per eviction and runs the in-use streak.
// It is called with c.mu held; the streak is c's.
func (c *recallCorpusShared) logEvictionsLocked(log *slog.Logger, evicted []recallCorpusEviction, retained int64, now time.Time) {
	s := &c.streak
	if s.count > 0 && now.Sub(s.last) >= recallEvictStreakWindow {
		if s.warned && log != nil {
			log.Info("recall corpus eviction streak ended", "evictions_in_use", s.count, "evicted_bytes", s.evictedBytes,
				"streak_ms", s.last.Sub(s.started).Milliseconds(), "quiet_ms", now.Sub(s.last).Milliseconds())
		}
		*s = recallEvictStreak{}
	}
	for _, e := range evicted {
		inUse := now.Sub(e.held.lastUsed) < recallCorpusInUse
		if log != nil {
			log.Debug("recall_corpus_evicted", "database", e.slot.database, "archive", e.slot.archive, "intent", e.slot.intent,
				"config_revision", e.slot.revision, "cause", e.cause, "approx_bytes", e.held.bytes,
				"idle_ms", now.Sub(e.held.lastUsed).Milliseconds(), "in_use", inUse, "retained_all_databases_bytes", retained)
		}
		if e.cause != "byte_budget" || !inUse {
			continue
		}
		if s.count == 0 {
			s.started = now
		}
		s.count, s.last, s.evictedBytes = s.count+1, now, s.evictedBytes+e.held.bytes
		if !s.warned && (s.count >= recallEvictStreakHolds || now.Sub(s.started) >= recallEvictStreakWindow) {
			s.warned = true
			if log != nil {
				log.Warn("recall corpora still in use are evicted by the byte budget; recalls rebuild them", "database", e.slot.database,
					"evictions_in_use", s.count, "evicted_bytes", s.evictedBytes, "retained_all_databases_bytes", retained,
					"budget_bytes", c.budgetBytes(0), "effect", "each recall or whiff of an evicted database rebuilds its corpus (seconds at Pokedex size)")
			}
		}
	}
}
