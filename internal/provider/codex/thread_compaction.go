package codex

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexAutoCompactKey is Codex's own setting for the context size at which it
// compacts by itself: "Token threshold that triggers automatic history
// compaction" (codex-rs config_toml.rs). Codex checks it after every model
// request of a turn and compacts before the next request, and checks it again
// before the first request of a turn. Unset, Codex compacts at 90% of the
// model's full context window (codex-rs openai_models.rs
// auto_compact_token_limit), which can be above Gormlin's usable budget.
// Codex never raises it past that 90%; it only lowers the threshold.
const codexAutoCompactKey = "model_auto_compact_token_limit"

// threadCompaction is the automatic compaction threshold one dispatch gives
// its thread: the host's own threshold over the usable budget
// (seam.DispatchContextBudget.AutoCompactTokens), never a second number.
type threadCompaction struct {
	tokens       int64
	usable       int64
	window       int64
	windowSource string
	reason       string // why no threshold is sent
}

func threadCompactionFor(budget *seam.DispatchContextBudget) threadCompaction {
	if budget == nil {
		return threadCompaction{reason: "request_not_budgeted"}
	}
	out := threadCompaction{tokens: budget.AutoCompactTokens, usable: budget.UsableTokens,
		window: budget.WindowTokens, windowSource: budget.WindowSource}
	if out.tokens <= 0 {
		out.tokens, out.reason = 0, "context_budget_not_viable"
	}
	return out
}

// apply adds the threshold to a thread/start or thread/resume config map
// (ThreadStartParams.config: config.toml overrides for this thread).
func (c threadCompaction) apply(config map[string]any) map[string]any {
	if c.tokens <= 0 {
		return config
	}
	if config == nil {
		config = map[string]any{}
	}
	config[codexAutoCompactKey] = c.tokens
	return config
}

func (c threadCompaction) attrs(extra ...any) []any {
	return append([]any{"auto_compact_tokens", c.tokens, "usable_tokens", c.usable,
		"window_tokens", c.window, "window_source", c.windowSource}, extra...)
}

// logSent says what the thread was given. Codex applies a thread's config
// when it loads the thread; a thread this app-server already has loaded and
// subscribed keeps the value it was loaded with (codex-rs thread_processor.rs
// "config overrides were provided and ignored while running").
func (c threadCompaction) logSent(log *slog.Logger, method, thread string) {
	if c.tokens > 0 {
		log.Info("codex: thread automatic compaction threshold sent", c.attrs("method", method, "thread_id", thread,
			"setting", codexAutoCompactKey, "threshold_source", "host usable budget",
			"compacted_by", "codex, before its next request once the context reaches auto_compact_tokens",
			"applies", "when Codex loads the thread; a thread already loaded keeps the value it was loaded with")...)
		return
	}
	log.Warn("codex: thread automatic compaction threshold not sent", c.attrs("method", method, "thread_id", thread,
		"reason", c.reason, "effect", "Codex compacts at its own default, 90% of the model's full window, which can be above the usable budget")...)
}
