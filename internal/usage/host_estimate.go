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
}
