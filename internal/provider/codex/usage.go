package codex

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func usageObservation(info tokenUsageInfo, session *seam.ProviderSession, sourceMethod, reason string, observedAt time.Time) seam.UsageObservation {
	o := seam.UsageObservation{
		Source:          "codex.app-server." + sourceMethod,
		Scope:           "thread_cumulative",
		ProviderSession: session,
		ObservedAt:      observedAt.UTC(),
		EvidenceClass:   "vendor_asserted",
		Reason:          reason,
	}
	if session != nil {
		o.SourceKey = fmt.Sprintf("%s/%s", session.ProviderSessionID, session.ProviderTurnID)
	}
	var totalFacts map[string]int64
	o.Counters, totalFacts, _ = counters(info.Total, "total")
	last, lastFacts, lastComplete := counters(info.Last, "last")
	if info.Last != nil {
		o.Last = &last
	}
	facts := totalFacts
	if facts == nil {
		facts = make(map[string]int64)
	}
	if len(lastFacts) > 0 {
		for key, value := range lastFacts {
			facts[key] = value
		}
	}
	if info.ModelContextWindow != nil {
		facts["model_context_window"] = *info.ModelContextWindow
	}
	o.RawFacts, _ = json.Marshal(facts)
	o.Complete = info.Total != nil && info.Last != nil && lastComplete && countersComplete(info.Total)
	return o
}

func counters(c *tokenCount, prefix string) (seam.UsageCounters, map[string]int64, bool) {
	if c == nil {
		return seam.UsageCounters{}, nil, false
	}
	facts := make(map[string]int64)
	put := func(name string, value *int64) *int64 {
		if value == nil {
			return nil
		}
		facts[prefix+"_"+name] = *value
		copyValue := *value
		return &copyValue
	}
	counters := seam.UsageCounters{
		InputTokens:      put("input_tokens", c.InputTokens),
		CacheReadTokens:  put("cached_input_tokens", c.CachedInputTokens),
		CacheWriteTokens: put("cache_write_input_tokens", c.CacheWriteInputTokens),
		OutputTokens:     put("output_tokens", c.OutputTokens),
		ReasoningTokens:  put("reasoning_output_tokens", c.ReasoningOutputTokens),
		TotalTokens:      put("total_tokens", c.TotalTokens),
	}
	complete := countersComplete(c)
	return counters, facts, complete
}

func countersComplete(c *tokenCount) bool {
	return c != nil && c.InputTokens != nil && c.CachedInputTokens != nil &&
		c.OutputTokens != nil && c.ReasoningOutputTokens != nil && c.TotalTokens != nil
}
