package seam

// Basis names for the counters of a UsageHostEstimate.
const (
	UsageEstimateBasisHostRequest    = "host_request_estimate"
	UsageEstimateBasisStreamedOutput = "streamed_output_estimate"
)

// Reasons a request reached the provider yet carries a host estimate.
const (
	UsageEstimateCancelled = "cancelled_before_provider_usage"
	UsageEstimateNoUsage   = "provider_reported_no_usage"
)

// UsageHostEstimate is what the host measured for a request that reached the
// provider but whose usage the provider never reported (a cancelled stream
// has no terminal event). It prices the request instead of leaving it unpriced
// and is always shown as an estimate: the row's coverage is "estimated" and
// the counters below are the host's, not the provider's.
type UsageHostEstimate struct {
	Reason       string `json:"reason"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	InputBasis   string `json:"input_basis"`
	OutputBasis  string `json:"output_basis"`
}
