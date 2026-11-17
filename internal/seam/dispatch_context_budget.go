package seam

import "encoding/json"

// DispatchContextBudget is the context the message authority budgeted one
// provider request against, carried to the adapter so the adapter's dispatch
// receipt can show it beside the window the provider actually runs (the two
// must be equal, and one log line shows both).
// Nil means the request was not budgeted (context preparation requests,
// provider-native compaction, callers outside the message authority).
type DispatchContextBudget struct {
	// WindowTokens is the raw window preparation used: the measured or
	// resolved window after the agent's configured cap and any overflow
	// recovery target.
	WindowTokens int64
	// UsableTokens is WindowTokens minus the reply reserve; 0 when the
	// policy leaves no usable budget.
	UsableTokens int64
	// WindowSource is the measurement's window source (ContextWindowSource*).
	WindowSource string
	// HostToolTokens is EstimateToolDefinitionTokens of the host catalog.
	HostToolTokens int64
	// HostToolsPredictedWithheld is set when the adapter's HostToolWindowPolicy
	// said the host tools do not fit WindowTokens, so preparation did not
	// count them. The adapter still decides against the window it observes.
	HostToolsPredictedWithheld bool
	// AutoCompactTokens is the context size at which the host's policy
	// requires compaction (contextbudget.Policy.AutoSummarizeFrom over this
	// budget); 0 when the budget is not viable. A native agent that compacts
	// by itself between its own requests is configured with this number.
	AutoCompactTokens int64
}

// HostToolWindowPolicy is implemented by an adapter that leaves the host tool
// definitions out of a request whose context window cannot hold them beside
// the conversation, instead of sending a request the provider rejects as too
// long on every turn. Ollama runs most models with a 4,096-token window on a
// 16 GB computer, far smaller than Gormlin's tool catalog. Preparation asks
// it so compaction never budgets tools that will not be sent.
type HostToolWindowPolicy interface {
	HostToolsFit(toolTokens, windowTokens int64) bool
}

// HostToolsWithheld reports, on a DispatchOutcome, that the adapter sent the
// request without the host tool definitions because the window it runs with
// cannot hold them. Notice is the Gormlin-authored operator sentence (numbers,
// the model id and the remedy; never provider text) that the message
// authority records as a durable conversation notice.
type HostToolsWithheld struct {
	ToolTokens           int64
	WindowTokens         int64
	RequiredWindowTokens int64
	Notice               string
}

// EstimateToolDefinitionTokens is Gormlin's one estimate of a tool catalog's
// prompt cost, shared by context preparation and the adapters that decide
// whether the catalog fits: one token per three bytes of its JSON.
func EstimateToolDefinitionTokens(definitions []ToolDefinition) int64 {
	if len(definitions) == 0 {
		return 0
	}
	raw, _ := json.Marshal(definitions)
	return int64(len(raw)+2) / 3
}
