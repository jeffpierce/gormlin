package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type usageObserverContextKey struct{}
type usageRequestIDContextKey struct{}

func withUsageObserver(ctx context.Context, observer seam.UsageObserver, requestID string) context.Context {
	ctx = context.WithValue(ctx, usageObserverContextKey{}, observer)
	return context.WithValue(ctx, usageRequestIDContextKey{}, requestID)
}

func usageObserverFromContext(ctx context.Context) (seam.UsageObserver, string) {
	observer, _ := ctx.Value(usageObserverContextKey{}).(seam.UsageObserver)
	requestID, _ := ctx.Value(usageRequestIDContextKey{}).(string)
	return observer, requestID
}

func (s *streamState) observeUsage(reason string) error {
	if s.usageObserver == nil || len(s.usageFacts) == 0 {
		return nil
	}
	observation := usageObservation(s.usage(), s.providerSession, s.requestID, reason, time.Now())
	observation.Allowance = s.allowance
	if err := s.usageObserver.Observe(context.WithoutCancel(s.ctx), observation); err != nil {
		return fmt.Errorf("anthropic: observe usage: %w", err)
	}
	return nil
}

func (s *streamState) usage() *seam.Usage {
	if len(s.usageFacts) == 0 && s.observedServiceTier == "" {
		return nil
	}
	facts, err := json.Marshal(s.usageFacts)
	if err != nil {
		return nil
	}
	return &seam.Usage{Source: "anthropic.messages", Confidence: "provider_reported", Facts: facts,
		ObservedServiceTier: s.observedServiceTier}
}

// usageObservation translates only numeric Anthropic usage facts. Provider
// objects and error bodies stay at the adapter boundary; the usage seam gets
// nullable counters and a small allowlisted fact set.
func usageObservation(usage *seam.Usage, session *seam.ProviderSession, requestID, reason string, observedAt time.Time) seam.UsageObservation {
	o := seam.UsageObservation{
		Source: "anthropic.messages.usage",
		// A streamed request can publish several cumulative snapshots. Leave
		// occurrence identity to the host rather than collapsing them all onto
		// the HTTP request ID.
		SourceKey:         "",
		Scope:             "request_cumulative",
		ProviderRequestID: requestID,
		ProviderSession:   session,
		ObservedAt:        observedAt.UTC(),
		EvidenceClass:     "vendor_asserted",
		Reason:            reason,
	}
	if usage == nil {
		return o
	}
	o.ObservedServiceTier = seam.BoundedObservedServiceTier(usage.ObservedServiceTier)
	var facts map[string]json.RawMessage
	if json.Unmarshal(usage.Facts, &facts) != nil {
		return o
	}
	raw := make(map[string]int64)
	read := func(name string) (*int64, bool) {
		value, ok := numericFact(facts[name])
		if !ok {
			return nil, false
		}
		raw[name] = value
		return &value, true
	}
	input, inputOK := read("input_tokens")
	output, outputOK := read("output_tokens")
	cacheRead, cacheReadOK := read("cache_read_input_tokens")
	cacheWrite, cacheWriteOK := read("cache_creation_input_tokens")
	cacheWrite5m, cacheWrite5mOK := read("ephemeral_5m_input_tokens")
	cacheWrite1h, cacheWrite1hOK := read("ephemeral_1h_input_tokens")
	cacheDurationsMalformed := malformedNumericFact(facts, "ephemeral_5m_input_tokens") || malformedNumericFact(facts, "ephemeral_1h_input_tokens")
	reasoning, reasoningOK := read("thinking_tokens")
	if !reasoningOK {
		reasoning, _ = read("reasoning_tokens")
	}
	providerTotal, providerTotalOK := read("total_tokens")
	cacheDurationsValid := !cacheDurationsMalformed
	if (cacheWrite5mOK || cacheWrite1hOK) && !cacheWriteOK {
		cacheDurationsValid = false
	}
	if cacheWrite5mOK && cacheWrite1hOK {
		if durationTotal, ok := addTokens(*cacheWrite5m, *cacheWrite1h); !ok || !cacheWriteOK || durationTotal != *cacheWrite {
			cacheDurationsValid = false
		}
	}
	if cacheWriteOK && cacheWrite5mOK && *cacheWrite5m > *cacheWrite {
		cacheDurationsValid = false
	}
	if cacheWriteOK && cacheWrite1hOK && *cacheWrite1h > *cacheWrite {
		cacheDurationsValid = false
	}
	if !cacheDurationsValid {
		cacheWrite5m, cacheWrite1h = nil, nil
		cacheWrite5mOK, cacheWrite1hOK = false, false
	}
	canonicalInput := input
	derivedInput := false
	derivedTotal := false
	// Anthropic's prompt-caching token breakdown defines total input as
	// cache_read_input_tokens + cache_creation_input_tokens + input_tokens
	// (platform.claude.com/docs/en/build-with-claude/prompt-caching).
	if inputOK && cacheReadOK && cacheWriteOK {
		if value, ok := addTokens(*input, *cacheRead, *cacheWrite); ok {
			canonicalInput = &value
			derivedInput = true
		} else {
			canonicalInput = nil
		}
	} else {
		// Cache components are nullable facts. Without both, preserve the
		// provider input but leave cache-inclusive canonical input unknown.
		canonicalInput = nil
	}
	if canonicalInput != nil && cacheDurationsValid {
		if cacheWrite5mOK && *cacheWrite5m > *canonicalInput {
			cacheDurationsValid = false
		}
		if cacheWrite1hOK && *cacheWrite1h > *canonicalInput {
			cacheDurationsValid = false
		}
		if !cacheDurationsValid {
			cacheWrite5m, cacheWrite1h = nil, nil
			cacheWrite5mOK, cacheWrite1hOK = false, false
		}
	}
	canonicalTotal := providerTotal
	if !providerTotalOK && canonicalInput != nil && outputOK {
		if value, ok := addTokens(*canonicalInput, *output); ok {
			canonicalTotal = &value
			derivedTotal = true
		}
	}
	if canonicalInput != nil && derivedInput {
		raw["canonical_input_tokens"] = *canonicalInput
	}
	if canonicalTotal != nil && derivedTotal {
		raw["canonical_total_tokens"] = *canonicalTotal
	}
	o.Counters = seam.UsageCounters{
		InputTokens:        canonicalInput,
		OutputTokens:       output,
		CacheReadTokens:    cacheRead,
		CacheWriteTokens:   cacheWrite,
		CacheWrite5mTokens: cacheWrite5m,
		CacheWrite1hTokens: cacheWrite1h,
		ReasoningTokens:    reasoning,
		TotalTokens:        canonicalTotal,
	}
	if derivedInput || derivedTotal {
		o.EvidenceClass = "gormlin_inferred"
		o.Reason += ";arithmetic_over_vendor_facts"
	}
	if !cacheDurationsValid {
		o.Reason += ";cache_creation_duration_invalid_inconsistent_or_overflow"
		o.EvidenceClass = "gormlin_inferred"
	}
	o.RawFacts, _ = json.Marshal(raw)
	// Anthropic's streamed usage is a request snapshot. Counter completeness
	// is independent of whether the stream later ended cleanly.
	o.Complete = o.Counters.InputTokens != nil && o.Counters.OutputTokens != nil
	return o
}

func malformedNumericFact(facts map[string]json.RawMessage, name string) bool {
	raw, ok := facts[name]
	return ok && len(raw) > 0 && string(raw) != "null" && !validUsageCount(raw)
}

func validUsageCount(raw json.RawMessage) bool {
	_, ok := numericFact(raw)
	return ok
}

func addTokens(values ...int64) (int64, bool) {
	const maxInt64 = int64(1<<63 - 1)
	sum := int64(0)
	for _, value := range values {
		if value < 0 || value > maxInt64-sum {
			return 0, false
		}
		sum += value
	}
	return sum, true
}

func numericFact(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var value int64
	if json.Unmarshal(raw, &value) != nil || value < 0 {
		return 0, false
	}
	return value, true
}
