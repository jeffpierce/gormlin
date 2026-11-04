package usage

import "github.com/jeffpierce/gormlin/internal/seam"

// applyHostEstimate prices a request that reached the provider whose usage the
// provider never reported. The counters become the host's estimate, the row's
// coverage says "estimated", and the estimate names its reason and the basis
// of each counter. A request that never reached the provider does not get here.
func (s *Store) applyHostEstimate(v *seam.UsageAttemptView, e seam.UsageHostEstimate) {
	input, output, total := e.InputTokens, e.OutputTokens, e.InputTokens+e.OutputTokens
	v.Counters.InputTokens, v.Counters.OutputTokens, v.Counters.TotalTokens = &input, &output, &total
	v.Coverage = "estimated"
	v.HostEstimate = &e
	s.log.Info("usage: request priced from host estimate", "module", "usage", "receipt", true,
		"operation_id", v.Attribution.OperationID, "trace_id", v.Attribution.TraceID, "attempt_id", v.Attribution.AttemptID,
		"outcome", v.Outcome, "reason", e.Reason, "input_tokens", input, "input_basis", e.InputBasis,
		"output_tokens", output, "output_basis", e.OutputBasis, "decision", "estimated",
		"effect", "the usage log prices this request from the host estimate and marks it estimated")
}
