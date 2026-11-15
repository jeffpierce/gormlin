package seam

// CompatProbeAttempt reports one requested chat, including a parameter retry.
// Numeric facts are cumulative for this request, never added across chunks.
// Stream completion, accounting and settings publication are separate facts.
type CompatProbeAttempt struct {
	AttemptID         OpaqueID `json:"attempt_id"`
	Ordinal           int      `json:"ordinal"`
	TokenLimitParam   string   `json:"token_limit_param"`
	HTTPStatus        int      `json:"http_status"`
	Dispatched        bool     `json:"dispatched"`
	Cause             string   `json:"cause,omitempty"`
	ValidChunks       int      `json:"valid_chunks"`
	UsageChunks       int      `json:"usage_chunks"`
	Terminal          string   `json:"terminal,omitempty"`
	StreamComplete    bool     `json:"stream_complete"`
	UsageComplete     bool     `json:"usage_complete"` // latest object, not merged old evidence
	ProviderError     bool     `json:"provider_error"`
	ProviderRequestID string   `json:"provider_request_id,omitempty"`
	RejectionCode     string   `json:"rejection_code,omitempty"`
	RejectionParam    string   `json:"rejection_param,omitempty"`
	// ToolResult is accepted_request, rejected_parameter, or unknown. It is
	// evidence for this report's exact model, never a host capability claim.
	ToolResult               string        `json:"tool_result"`
	Counters                 UsageCounters `json:"counters"`
	AccountingState          string        `json:"accounting_state"`
	AccountingCause          string        `json:"accounting_cause,omitempty"`
	AccountingWaitMS         int64         `json:"accounting_wait_ms"`
	AccountingBudgetExceeded bool          `json:"accounting_budget_exceeded"`
}
