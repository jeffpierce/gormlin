package compatinfo

import (
	"encoding/json"
	"math"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const probeUsageSource = "openaicompat.chat.completions"

// Share Chat Completions counter normalization. Only its known numeric fields
// and host-reported cost survive, never arbitrary response content.
func probeUsageView(raw json.RawMessage) (*seam.Usage, error) {
	var wire struct {
		openai.ChatUsage
		Cost *float64 `json:"cost"`
	}
	if !openai.JSONObject(raw) || json.Unmarshal(raw, &wire) != nil {
		return nil, typed("stream_usage_invalid", 0)
	}
	view, err := openai.ChatUsageView(&wire.ChatUsage, probeUsageSource)
	if err != nil {
		return nil, typed("stream_usage_invalid", 0)
	}
	if wire.Cost == nil {
		return view, nil
	}
	if *wire.Cost < 0 || math.IsInf(*wire.Cost, 0) || math.IsNaN(*wire.Cost) {
		return nil, typed("stream_usage_invalid", 0)
	}
	facts := map[string]json.RawMessage{}
	if view == nil {
		view = &seam.Usage{Source: probeUsageSource, Confidence: "provider_reported"}
	} else if err := json.Unmarshal(view.Facts, &facts); err != nil {
		return nil, err
	}
	facts["host_reported_cost"], _ = json.Marshal(*wire.Cost)
	view.Facts, err = json.Marshal(facts)
	return view, err
}

// Retain known cumulative fields while replacing, never adding, later values.
func mergeProbeCounters(old, next seam.UsageCounters) seam.UsageCounters {
	keep := func(before, after *int64) *int64 {
		if after != nil {
			return after
		}
		return before
	}
	next.InputTokens = keep(old.InputTokens, next.InputTokens)
	next.OutputTokens = keep(old.OutputTokens, next.OutputTokens)
	next.TotalTokens = keep(old.TotalTokens, next.TotalTokens)
	next.CacheReadTokens = keep(old.CacheReadTokens, next.CacheReadTokens)
	next.CacheWriteTokens = keep(old.CacheWriteTokens, next.CacheWriteTokens)
	next.CacheWrite5mTokens = keep(old.CacheWrite5mTokens, next.CacheWrite5mTokens)
	next.CacheWrite1hTokens = keep(old.CacheWrite1hTokens, next.CacheWrite1hTokens)
	next.ReasoningTokens = keep(old.ReasoningTokens, next.ReasoningTokens)
	return next
}
