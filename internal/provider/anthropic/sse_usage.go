package anthropic

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *streamState) mergeUsage(raw json.RawMessage) error {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var incoming map[string]json.RawMessage
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return err
	}
	for key, value := range incoming {
		switch key {
		case "service_tier":
			var tier string
			if json.Unmarshal(value, &tier) == nil && tier != "" {
				s.observedServiceTier = seam.BoundedObservedServiceTier(tier)
			}
		case "input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "reasoning_tokens", "total_tokens":
			s.usageFacts[key] = boundedUsageCount(value)
		case "cache_creation":
			mergeCacheCreation(s.usageFacts, value)
		case "output_tokens_details":
			mergeOutputDetails(s.usageFacts, value)
		}
	}
	return nil
}

func mergeCacheCreation(facts map[string]json.RawMessage, raw json.RawMessage) {
	var cache map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cache); err != nil {
		cache = nil
	}
	for _, duration := range []string{"ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens"} {
		count, ok := cache[duration]
		if !ok {
			facts[duration] = json.RawMessage("null")
			continue
		}
		facts[duration] = boundedUsageCount(count)
	}
}

// mergeOutputDetails keeps the thinking share of output_tokens. A streamed reply
// carries it only on the final message_delta, so a frame without it changes
// nothing.
func mergeOutputDetails(facts map[string]json.RawMessage, raw json.RawMessage) {
	var details struct {
		ThinkingTokens json.RawMessage `json:"thinking_tokens"`
	}
	if json.Unmarshal(raw, &details) != nil || len(details.ThinkingTokens) == 0 {
		return
	}
	facts["thinking_tokens"] = boundedUsageCount(details.ThinkingTokens)
}

func boundedUsageCount(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return json.RawMessage("null")
	}
	if _, ok := numericFact(raw); !ok {
		return json.RawMessage("null")
	}
	return append(json.RawMessage(nil), raw...)
}
