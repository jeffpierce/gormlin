package ollama

import (
	"encoding/json"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (d *decoder) readUsage(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return responseFail("invalid_usage_envelope")
	}
	for _, key := range []string{"prompt_eval_count", "prompt_eval_cached_count", "eval_count", "total_duration", "load_duration", "prompt_eval_duration", "eval_duration"} {
		value, exists := fields[key]
		if !exists {
			continue
		}
		var n int64
		if string(value) == "null" || json.Unmarshal(value, &n) != nil || n < 0 {
			return responseFail("invalid_usage_fact")
		}
		d.facts[key] = n
	}
	return nil
}

func observeUsage(facts map[string]int64, requestID string, terminal bool, windowEvidence *seam.ContextWindowEvidence) seam.UsageObservation {
	read := func(key string) *int64 {
		n, ok := facts[key]
		if !ok {
			return nil
		}
		return &n
	}
	out := seam.UsageObservation{Source: "ollama.chat.usage", Scope: "request_cumulative", ProviderRequestID: requestID, ObservedAt: time.Now().UTC(), EvidenceClass: "vendor_asserted", Reason: "stream_incomplete"}
	out.ContextWindow = windowEvidence
	out.Counters = seam.UsageCounters{InputTokens: read("prompt_eval_count"), OutputTokens: read("eval_count"), CacheReadTokens: read("prompt_eval_cached_count")}
	if terminal {
		out.Reason = "complete"
	}
	out.Complete = terminal && out.Counters.InputTokens != nil && out.Counters.OutputTokens != nil
	if out.Counters.InputTokens != nil && out.Counters.OutputTokens != nil && *out.Counters.InputTokens <= math.MaxInt64-*out.Counters.OutputTokens {
		total := *out.Counters.InputTokens + *out.Counters.OutputTokens
		out.Counters.TotalTokens = &total
		// Explicit numeric derived fact; original counters retain vendor semantics.
		facts["canonical_total_tokens"] = total
		out.EvidenceClass = "gormlin_inferred"
		out.Reason += ";arithmetic_over_vendor_facts"
	}
	out.RawFacts, _ = json.Marshal(facts)
	return out
}
