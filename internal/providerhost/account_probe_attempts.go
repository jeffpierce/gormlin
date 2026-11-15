package providerhost

import "github.com/jeffpierce/gormlin/internal/seam"

func cloneProbeAttempts(attempts []seam.CompatProbeAttempt) []seam.CompatProbeAttempt {
	out := append([]seam.CompatProbeAttempt{}, attempts...)
	clone := func(value *int64) *int64 {
		if value == nil {
			return nil
		}
		copy := *value
		return &copy
	}
	for i := range out {
		c := &out[i].Counters
		c.InputTokens, c.OutputTokens, c.TotalTokens = clone(c.InputTokens), clone(c.OutputTokens), clone(c.TotalTokens)
		c.CacheReadTokens, c.CacheWriteTokens = clone(c.CacheReadTokens), clone(c.CacheWriteTokens)
		c.CacheWrite5mTokens, c.CacheWrite1hTokens = clone(c.CacheWrite5mTokens), clone(c.CacheWrite1hTokens)
		c.ReasoningTokens = clone(c.ReasoningTokens)
	}
	return out
}

// A read consumer may mutate its returned projection. No nested account fact
// may alias the command-owned observation or the retained pending outcome.
func cloneProbeAccount(account *seam.CompatAccountView) *seam.CompatAccountView {
	if account == nil {
		return nil
	}
	out := *account
	clone := func(value *float64) *float64 {
		if value == nil {
			return nil
		}
		copy := *value
		return &copy
	}
	out.LimitRemaining = clone(account.LimitRemaining)
	out.UsageDaily, out.UsageWeekly, out.UsageMonthly = clone(account.UsageDaily), clone(account.UsageWeekly), clone(account.UsageMonthly)
	if account.IsFreeTier != nil {
		value := *account.IsFreeTier
		out.IsFreeTier = &value
	}
	return &out
}
