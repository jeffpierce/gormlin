package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type usageWire struct {
	PromptTokens     *int64 `json:"prompt_tokens"`
	CompletionTokens *int64 `json:"completion_tokens"`
	TotalTokens      *int64 `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func usageFacts(value *usageWire) (map[string]int64, error) {
	if value == nil {
		return nil, nil
	}
	facts := make(map[string]int64, 6)
	add := func(name string, number *int64) error {
		if number == nil {
			return nil
		}
		if *number < 0 {
			return fmt.Errorf("openai: negative usage fact %s", name)
		}
		facts[name] = *number
		return nil
	}
	if err := add("prompt_tokens", value.PromptTokens); err != nil {
		return nil, err
	}
	if err := add("completion_tokens", value.CompletionTokens); err != nil {
		return nil, err
	}
	if err := add("total_tokens", value.TotalTokens); err != nil {
		return nil, err
	}
	if err := add("cached_tokens", value.PromptDetails.CachedTokens); err != nil {
		return nil, err
	}
	if err := add("cache_write_tokens", value.PromptDetails.CacheWriteTokens); err != nil {
		return nil, err
	}
	if err := add("reasoning_tokens", value.CompletionDetails.ReasoningTokens); err != nil {
		return nil, err
	}
	return facts, nil
}

func usageView(value *usageWire) (*seam.Usage, error) {
	facts, err := usageFacts(value)
	if err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(facts)
	if err != nil {
		return nil, err
	}
	return &seam.Usage{Source: "openai.chat.completions", Confidence: "provider_reported", Facts: raw}, nil
}

func observeUsageSource(ctx context.Context, observer seam.UsageObserver, usage *seam.Usage, requestID string, complete bool, reasonOverride, source string) error {
	if observer == nil {
		return nil
	}
	observation, err := usageObservation(usage, requestID, complete, reasonOverride, source)
	if err != nil {
		return err
	}
	return observer.Observe(context.WithoutCancel(ctx), observation)
}

func usageObservation(usage *seam.Usage, requestID string, complete bool, reasonOverride, source string) (seam.UsageObservation, error) {
	reason := "usage_unavailable"
	if !complete {
		reason = "stream_incomplete"
	}
	if reasonOverride != "" {
		reason = reasonOverride
	}
	observation := seam.UsageObservation{Source: source + ".usage", Scope: "request_cumulative", ProviderRequestID: requestID, ObservedAt: time.Now().UTC(), EvidenceClass: "vendor_asserted", Reason: reason}
	if usage != nil {
		facts, err := counterFacts(usage.Facts)
		if err != nil {
			return observation, err
		}
		observation.ObservedServiceTier = seam.BoundedObservedServiceTier(usage.ObservedServiceTier)
		read := func(name string) *int64 {
			value, ok := facts[name]
			if !ok || value < 0 {
				return nil
			}
			return &value
		}
		observation.Counters = seam.UsageCounters{InputTokens: read("prompt_tokens"), OutputTokens: read("completion_tokens"), TotalTokens: read("total_tokens"), CacheReadTokens: read("cached_tokens"), CacheWriteTokens: read("cache_write_tokens"), ReasoningTokens: read("reasoning_tokens")}
		observation.RawFacts = append([]byte(nil), usage.Facts...)
		observation.Complete = complete && observation.Counters.InputTokens != nil && observation.Counters.OutputTokens != nil
		if observation.Complete {
			observation.Reason = "complete"
		} else if complete {
			observation.Reason = "usage_incomplete"
		}
	}
	return observation, nil
}

func withObservedServiceTier(usage *seam.Usage, source, tier string) *seam.Usage {
	tier = seam.BoundedObservedServiceTier(tier)
	if usage == nil && tier == "" {
		return nil
	}
	if usage == nil {
		usage = &seam.Usage{Source: source, Confidence: "provider_reported"}
	}
	usage.ObservedServiceTier = tier
	return usage
}

// counterFacts reads the integer counters out of a usage facts object. Facts
// that are not counters (a host-reported cost is a decimal) are kept in the raw
// facts and skipped here; a counter that is not an integer is still invalid.
func counterFacts(raw json.RawMessage) (map[string]int64, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var numbers map[string]json.Number
	if json.Unmarshal(raw, &numbers) != nil {
		return nil, fmt.Errorf("openai: usage facts are invalid")
	}
	facts := make(map[string]int64, len(numbers))
	for name, number := range numbers {
		if value, err := number.Int64(); err == nil {
			facts[name] = value
		} else if !strings.HasPrefix(name, "host_reported_") {
			return nil, fmt.Errorf("openai: usage facts are invalid")
		}
	}
	return facts, nil
}
