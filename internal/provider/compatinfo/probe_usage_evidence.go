package compatinfo

import (
	"encoding/json"
	"math"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Keep only the bounded numeric vocabulary shared with ChatUsageView. Invalid
// or unavailable replacements do not erase earlier evidence or certify it final.
func (o *streamObservation) usageMember(raw json.RawMessage, tier string) (bool, error) {
	o.UsageComplete = false
	if !present(raw) {
		return false, nil
	}
	var fields map[string]json.RawMessage
	if !openai.JSONObject(raw) || json.Unmarshal(raw, &fields) != nil {
		return false, typed("stream_usage_invalid", 0)
	}
	clean := map[string]any{}
	invalid, unavailable := false, false
	copyNumber := func(from map[string]json.RawMessage, to map[string]any, name string, decimal bool) {
		value, exists := from[name]
		if !exists {
			return
		}
		if !present(value) {
			unavailable = true
			return
		}
		if decimal {
			var number float64
			if json.Unmarshal(value, &number) != nil || number < 0 || math.IsInf(number, 0) || math.IsNaN(number) {
				invalid = true
			} else {
				to[name] = number
			}
			return
		}
		var number int64
		if json.Unmarshal(value, &number) != nil || number < 0 {
			invalid = true
		} else {
			to[name] = number
		}
	}
	for _, name := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		copyNumber(fields, clean, name, false)
	}
	copyNumber(fields, clean, "cost", true)
	for group, names := range map[string][]string{
		"prompt_tokens_details":     {"cached_tokens", "cache_write_tokens"},
		"completion_tokens_details": {"reasoning_tokens"},
	} {
		value, exists := fields[group]
		if !exists {
			continue
		}
		if !present(value) {
			unavailable = true
			continue
		}
		var nested map[string]json.RawMessage
		if !openai.JSONObject(value) || json.Unmarshal(value, &nested) != nil {
			invalid = true
			continue
		}
		out := map[string]any{}
		for _, name := range names {
			copyNumber(nested, out, name, false)
		}
		clean[group] = out
	}
	encoded, _ := json.Marshal(clean)
	next, err := probeUsageView(encoded)
	if err != nil {
		return false, err
	}
	if next != nil {
		next.ObservedServiceTier = seam.BoundedObservedServiceTier(tier)
		if next.ObservedServiceTier == "" && o.Usage != nil {
			next.ObservedServiceTier = o.Usage.ObservedServiceTier
		}
		previous, latest := map[string]json.RawMessage{}, map[string]json.RawMessage{}
		if o.Usage != nil {
			_ = json.Unmarshal(o.Usage.Facts, &previous)
		}
		_ = json.Unmarshal(next.Facts, &latest)
		current := !invalid && !unavailable
		for name := range previous {
			if _, exists := latest[name]; !exists {
				current = false
			}
		}
		for name, value := range latest {
			previous[name] = value // cumulative replacement, including explicit zero
		}
		next.Facts, _ = json.Marshal(previous)
		o.Usage, o.UsageChunks = next, o.UsageChunks+1
		o.UsageComplete = current && latest["prompt_tokens"] != nil && latest["completion_tokens"] != nil && latest["total_tokens"] != nil
	}
	if invalid {
		return next != nil, typed("stream_usage_invalid", 0)
	}
	return next != nil, nil
}

// Read numeric usage independently of outer metadata. A malformed identity,
// tier or choice cannot erase valid sibling usage, nor qualify the envelope.
func (o *streamObservation) envelopeUsage(raw []byte) (bool, error) {
	var body struct {
		Usage       json.RawMessage `json:"usage"`
		Error       json.RawMessage `json:"error"`
		ID          json.RawMessage `json:"id"`
		ServiceTier json.RawMessage `json:"service_tier"`
	}
	if !openai.JSONObject(raw) || json.Unmarshal(raw, &body) != nil {
		return false, typed("stream_invalid", 0)
	}
	var id, tier string
	idInvalid := present(body.ID) && json.Unmarshal(body.ID, &id) != nil
	tierInvalid := present(body.ServiceTier) && json.Unmarshal(body.ServiceTier, &tier) != nil
	if !idInvalid {
		if observed := openai.BoundedRequestID(id); observed != "" {
			o.RequestID = observed
		}
	}
	o.ErrorInBody = o.ErrorInBody || present(body.Error)
	var valid bool
	var err error
	if len(body.Usage) > 0 {
		valid, err = o.usageMember(body.Usage, tier)
	}
	if idInvalid || tierInvalid {
		return valid, typed("stream_invalid", 0)
	}
	return valid, err
}

// A rejected HTTP response is still a request. Its complete bounded JSON
// usage member is independent of HTTP failure and malformed outer metadata.
func (o *streamObservation) errorBodyUsage(raw []byte) {
	_, o.Err = o.envelopeUsage(raw)
}
