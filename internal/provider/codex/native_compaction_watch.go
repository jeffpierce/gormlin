package codex

// compactionWatch follows one turn's model requests against the automatic
// compaction threshold sent with the thread (thread_compaction.go). Codex
// checks the threshold after every request of a turn: its count is the last
// request's total tokens plus what was added since (codex-rs
// context_manager/history.rs get_total_token_usage), and when that reaches
// the threshold and the turn continues, it compacts before the next request
// (codex-rs session/turn.rs, CompactionPhase::MidTurn). The log therefore
// says at each request whether Codex had to compact, and for each compaction
// what it started from and ended at.
type compactionWatch struct {
	threshold threadCompaction
	requests  int64
	lastInput int64
	lastTotal int64
	// cumulative is the thread's running total at the last request. Codex
	// repeats the last request's usage when only rate limits change (codex-rs
	// session/mod.rs update_rate_limits); an unchanged running total is that
	// repeat, not a new request.
	cumulative int64
	// reached: the last request's context reached the threshold and no
	// compaction followed it yet.
	reached    bool
	compacting bool
	before     struct{ input, total, requests int64 }
	// estimateAfter is Codex's own count of the compacted context, reported
	// while compacting as a usage update with no input.
	estimateAfter int64
	after         bool
}

func (e turnEmitter) watchAttrs(extra ...any) []any {
	w := &e.signals.context
	return append(e.coordinates(w.threshold.attrs("conversation_id", e.conversationID, "requests_in_turn", w.requests)...), extra...)
}

// observeRequestContext reads one thread/tokenUsage/updated of this turn.
func (e turnEmitter) observeRequestContext(info tokenUsageInfo) {
	w := &e.signals.context
	if info.Last == nil || info.Last.InputTokens == nil {
		return
	}
	input, total := *info.Last.InputTokens, *info.Last.InputTokens
	if info.Last.TotalTokens != nil {
		total = *info.Last.TotalTokens
	}
	if input == 0 {
		// Not a model request: Codex's recount of its context, reported after
		// it installs a compaction (codex-rs session/mod.rs recompute_token_usage).
		if w.compacting {
			w.estimateAfter = total
		}
		e.log.Debug("codex: context recount reported", e.watchAttrs("context_tokens", total, "compacting", w.compacting)...)
		return
	}
	if info.Total != nil && info.Total.TotalTokens != nil {
		if *info.Total.TotalTokens == w.cumulative {
			return
		}
		w.cumulative = *info.Total.TotalTokens
	}
	if w.compacting {
		e.log.Debug("codex: compaction request usage reported", e.watchAttrs("input_tokens", input, "context_tokens", total)...)
		return
	}
	w.requests++
	attrs := e.watchAttrs("input_tokens", input, "context_tokens", total)
	if w.after {
		w.after = false
		e.log.Info("codex: first request after native compaction", append(attrs,
			"input_tokens_before_compaction", w.before.input, "codex_estimate_after_tokens", w.estimateAfter)...)
	}
	limit := w.threshold.tokens
	switch {
	case limit <= 0:
		e.log.Debug("codex: request context observed; no compaction threshold was sent", attrs...)
	case w.reached:
		e.log.Warn("codex: request sent after the context reached the compaction threshold, without compaction",
			append(attrs, "previous_context_tokens", w.lastTotal, "effect",
				"no compaction between two requests although the first reached the threshold sent with this thread")...)
	case total >= limit:
		e.log.Info("codex: request context reached the automatic compaction threshold", append(attrs,
			"decision", "Codex compacts before its next request in this turn, or before the first request of the next turn")...)
	default:
		e.log.Debug("codex: request context below the automatic compaction threshold", attrs...)
	}
	w.reached = limit > 0 && total >= limit
	w.lastInput, w.lastTotal = input, total
}

func (e turnEmitter) compactionStarted(itemID string) {
	w := &e.signals.context
	w.compacting, w.estimateAfter = true, 0
	w.before.input, w.before.total, w.before.requests = w.lastInput, w.lastTotal, w.requests
	phase := "mid_turn"
	if w.requests == 0 {
		phase = "before_first_request"
	}
	e.log.Info("codex: native context compaction started", e.watchAttrs("item_id", itemID, "compacted_by", "codex",
		"phase", phase, "input_tokens_before", w.before.input, "context_tokens_before", w.before.total,
		"threshold_reached", w.reached)...)
}

func (e turnEmitter) compactionFinished(itemID string) {
	w := &e.signals.context
	if !w.compacting {
		w.before.input, w.before.total, w.before.requests = w.lastInput, w.lastTotal, w.requests
	}
	w.compacting, w.reached, w.after = false, false, true
	after := any("not reported")
	if w.estimateAfter > 0 {
		after = w.estimateAfter
	}
	e.log.Info("codex: native context compaction completed", e.watchAttrs("item_id", itemID, "compacted_by", "codex",
		"input_tokens_before", w.before.input, "context_tokens_before", w.before.total,
		"codex_estimate_after_tokens", after)...)
}

// compactionUnfinished logs a turn that ended while Codex was compacting,
// with Codex's own error when it reported one.
func (e turnEmitter) compactionUnfinished(status string) {
	w := &e.signals.context
	w.compacting = false
	reason, httpStatus, message := "", 0, "Codex reported no error"
	if last := e.signals.lastError; last != nil {
		reason, httpStatus, message = last.Reason, last.HTTPStatus, last.Message
	}
	e.log.Warn("codex: native context compaction did not complete", e.watchAttrs("compacted_by", "codex",
		"turn_status", status, "input_tokens_before", w.before.input, "context_tokens_before", w.before.total,
		"provider_reason", reason, "http_status", httpStatus, "provider_message", message,
		"effect", "Gormlin saw no completed compaction in this turn")...)
}
