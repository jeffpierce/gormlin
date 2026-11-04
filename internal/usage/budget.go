package usage

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// budgetBoundWarned and budgetUnreadableWarned keep a per-request failure to one
// WARN on the transition into it; repeats log at debug.
var budgetBoundWarned, budgetUnreadableWarned atomic.Bool

// Session budget thresholds, in whole percent of the budget.
var budgetThresholds = [...]int{80, 100}

// maxBudgetConversations bounds the per-conversation totals kept in memory.
// Reaching it is logged once per request that cannot be added.
const maxBudgetConversations = 20000

// BudgetCrossing is one conversation passing one threshold of the session
// token budget with the request that just finished.
type BudgetCrossing struct {
	Conversation seam.OpaqueID
	Percent      int
	Tokens       int64
	Budget       int64
	At           time.Time
}

// budgetTotals is each conversation's input plus output tokens over every
// request line in the usage log. It is rebuilt from the log at start; which
// thresholds have warned is derived from these totals and the live budget
// (see announcedState), so neither a restart nor a budget change misleads.
type budgetTotals struct {
	mu        sync.Mutex
	tokens    map[seam.OpaqueID]int64
	observer  func(BudgetCrossing)
	announced announcedState
	// crossings is where each announced threshold was passed; it is rebuilt
	// from the log at start (see seedCrossings).
	crossings map[crossingKey]crossingRecord
	overBound bool
}

func newBudgetTotals() *budgetTotals {
	return &budgetTotals{tokens: map[seam.OpaqueID]int64{}, crossings: map[crossingKey]crossingRecord{}}
}

func lineTokens(c seam.UsageCounters) int64 {
	var n int64
	if c.InputTokens != nil {
		n += *c.InputTokens
	}
	if c.OutputTokens != nil {
		n += *c.OutputTokens
	}
	return n
}

// seedBudget totals the replayed request lines.
func (s *Store) seedBudget() {
	s.budget = newBudgetTotals()
	for _, st := range s.attempts.matching(func(*attemptState) bool { return true }) {
		s.budget.add(st.view.Attribution.ConversationID, lineTokens(st.view.Counters))
	}
	s.budget.mu.Lock()
	n := len(s.budget.tokens)
	s.budget.mu.Unlock()
	s.log.Info("usage: session totals seeded from log", "module", "usage", "conversations", n, "decision", "computed_in_memory")
}

func (b *budgetTotals) add(conversation seam.OpaqueID, tokens int64) (before, after int64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	before, known := b.tokens[conversation]
	if !known && len(b.tokens) >= maxBudgetConversations {
		b.overBound = true
		return 0, 0, false
	}
	after = before + tokens
	b.tokens[conversation] = after
	return before, after, true
}

// SetBudgetObserver installs who hears about threshold crossings. It runs
// inside the request's finalization, so it must not block.
func (s *Store) SetBudgetObserver(observe func(BudgetCrossing)) {
	s.budget.mu.Lock()
	s.budget.observer = observe
	s.budget.mu.Unlock()
}

// budgetFinished adds a finished request line to its conversation's total and
// reports each threshold it crossed. A warning never holds or stops a turn: a
// budget that cannot be read is logged and the request proceeds.
func (s *Store) budgetFinished(ctx context.Context, v seam.UsageAttemptView) {
	conversation := v.Attribution.ConversationID
	_, after, ok := s.budget.add(conversation, lineTokens(v.Counters))
	if !ok {
		level := slog.LevelDebug
		if budgetBoundWarned.CompareAndSwap(false, true) {
			level = slog.LevelWarn
		}
		s.log.Log(ctx, level, "usage: session total not kept", "module", "usage", "conversation_id", conversation,
			"bound", maxBudgetConversations, "decision", "not_counted", "effect", "this conversation gets no session budget warnings")
		return
	}
	budget, err := s.sessionBudget(ctx)
	if err != nil {
		level := slog.LevelDebug
		if budgetUnreadableWarned.CompareAndSwap(false, true) {
			level = slog.LevelWarn
		}
		s.log.Log(ctx, level, "usage: session budget unreadable", "module", "usage", "conversation_id", conversation,
			"decision", "no_warning_checked", "cause", err.Error(), "effect", "session budget warnings are not checked until the setting is readable")
		return
	}
	budgetUnreadableWarned.Store(false)
	crossed := s.budget.newlyCrossed(conversation, after, budget)
	if len(crossed) == 0 {
		return
	}
	now := time.Now().UTC()
	s.budget.mu.Lock()
	observe := s.budget.observer
	for _, percent := range crossed {
		s.budget.crossings[crossingKey{conversation, percent}] = crossingRecord{at: now, tokens: after, budget: budget}
	}
	s.budget.mu.Unlock()
	for _, percent := range crossed {
		s.log.Info("usage: session budget threshold crossed", "module", "usage", "receipt", true,
			"operation_id", v.Attribution.OperationID, "conversation_id", conversation, "percent", percent,
			"tokens_after", after, "budget", budget, "observer_installed", observe != nil)
		if observe != nil {
			observe(BudgetCrossing{Conversation: conversation, Percent: percent, Tokens: after, Budget: budget, At: now})
		}
	}
}

// sessionBudget is the live setting: tokens per conversation, 0 when off.
func (s *Store) sessionBudget(ctx context.Context) (int64, error) {
	snapshot, err := s.policyConfigAt(ctx, 0)
	if err != nil {
		return 0, err
	}
	return snapshot.Config.SessionBudgetTokens, nil
}

// UsageHistory serves the graphs and the budget standing.
func (s *Store) UsageHistory(ctx context.Context, request seam.UsageHistoryRequest) (seam.UsageHistoryReply, error) {
	reply, err := s.usageLog.History(time.Now(), request.Days, time.Local)
	if err != nil {
		return reply, err
	}
	budget, err := s.sessionBudget(ctx)
	if err != nil {
		return reply, err
	}
	reply.BudgetTokens = budget
	s.budget.mu.Lock()
	rows := make([]seam.UsageSessionBudget, 0, len(s.budget.tokens))
	for conversation, tokens := range s.budget.tokens {
		row := seam.UsageSessionBudget{ConversationID: conversation, Tokens: tokens}
		if budget > 0 {
			row.Percent = int(tokens * 100 / budget)
		}
		rows = append(rows, row)
	}
	s.budget.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Tokens != rows[j].Tokens {
			return rows[i].Tokens > rows[j].Tokens
		}
		return rows[i].ConversationID < rows[j].ConversationID
	})
	reply.SessionsTotal = len(rows)
	if len(rows) > seam.UsageHistorySessionsShown {
		rows = rows[:seam.UsageHistorySessionsShown]
	}
	reply.Sessions = rows
	s.log.Debug("usage: history served", "module", "usage", "days", reply.Days, "budget_tokens", budget,
		"sessions", reply.SessionsTotal, "sessions_shown", len(rows), "decision", "served")
	return reply, nil
}

var _ seam.UsageHistoryReader = (*Store)(nil)
