package gemini

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func usageObservation(facts map[string]int64, requestID string, complete bool) seam.UsageObservation {
	read := func(name string) *int64 {
		value, ok := facts[name]
		if !ok || value < 0 {
			return nil
		}
		return &value
	}
	o := seam.UsageObservation{Source: "gemini.generateContent.usage", Scope: "request_cumulative", ProviderRequestID: requestID, ObservedAt: time.Now().UTC(), EvidenceClass: "vendor_asserted", Reason: "stream_incomplete"}
	o.Counters = seam.UsageCounters{InputTokens: read("prompt_token_count"), CacheReadTokens: read("cached_content_token_count"), OutputTokens: read("candidates_token_count"), ReasoningTokens: read("thoughts_token_count"), TotalTokens: read("total_token_count")}
	if o.Counters.InputTokens != nil {
		// usageMetadata is proto3 JSON: a zero cachedContentTokenCount is
		// omitted, not unknown. Gemini bills no per-token cache write (implicit
		// caching only; Gormlin never creates explicit caches), so writes are 0.
		zero := int64(0)
		if o.Counters.CacheReadTokens == nil {
			o.Counters.CacheReadTokens = &zero
		}
		writes := int64(0)
		o.Counters.CacheWriteTokens = &writes
	}
	if candidates, thoughts := read("candidates_token_count"), read("thoughts_token_count"); candidates != nil && thoughts != nil {
		if sum, ok := addTokens(*candidates, *thoughts); ok {
			if prompt, total := read("prompt_token_count"), read("total_token_count"); prompt != nil && total != nil {
				if expected, ok := addTokens(*prompt, sum); !ok || expected != *total {
					o.Counters.OutputTokens = nil
					o.Reason = "usage_total_contradiction"
					o.Complete = false
					o.RawFacts, _ = json.Marshal(facts)
					return o
				}
			}
			o.Counters.OutputTokens = &sum
			facts = cloneFacts(facts)
			facts["canonical_output_token_count"] = sum
			o.EvidenceClass = "gormlin_inferred"
			o.Reason = "output_includes_thoughts"
		} else {
			o.Counters.OutputTokens = nil
			o.Reason = "output_token_overflow"
		}
	} else if candidates != nil {
		if prompt, total := read("prompt_token_count"), read("total_token_count"); prompt != nil && total != nil && *total >= *prompt {
			canonical := *total - *prompt
			if canonical >= *candidates {
				o.Counters.OutputTokens = &canonical
				facts = cloneFacts(facts)
				facts["canonical_output_token_count"] = canonical
				o.EvidenceClass = "gormlin_inferred"
				o.Reason = "output_from_total_and_prompt"
			} else {
				o.Counters.OutputTokens = nil
				o.Reason = "usage_total_contradiction"
			}
		} else {
			o.Counters.OutputTokens = nil
			o.Reason = "reasoning_count_missing"
		}
	}
	o.Complete = complete && o.Counters.InputTokens != nil && o.Counters.OutputTokens != nil
	if o.Complete && o.Reason == "stream_incomplete" {
		o.Reason = "complete"
	}
	o.RawFacts, _ = json.Marshal(facts)
	return o
}

func addTokens(a, b int64) (int64, bool) {
	if a < 0 || b < 0 || a > int64(^uint64(0)>>1)-b {
		return 0, false
	}
	return a + b, true
}

func cloneFacts(in map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(in)+1)
	for key, value := range in {
		out[key] = value
	}
	return out
}
