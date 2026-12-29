package compatinfo

import (
	"encoding/json"
	"math/big"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenRouter's price fields (PublicPricing and PricingOverride in
// https://openrouter.ai/docs/api-reference/models/get-models): dollars per
// token as strings, and overrides, each a set of prices with the conditions
// they apply under. A price an override leaves out is the normal one.
const (
	overridesKey = "overrides"
	minPromptKey = "min_prompt_tokens"
	reasoningKey = "internal_reasoning"
	requestKey   = "request"
)

// otherPriceKeys are price fields that charge for nothing Gormlin sends or
// asks for by itself (sound, web search).
var otherPriceKeys = map[string]bool{"input_cache_write_1h": true, "audio": true, "audio_output": true, "input_audio_cache": true,
	"image_output": true, "web_search": true, "discount": true}

// imageKeys are the prices for a picture sent, by its tokens or by the picture.
var imageKeys = []string{"image", "image_token"}

// pricedCategories are the prices a request is charged by its tokens, with
// their pricing category.
var pricedCategories = []struct{ key, category string }{{"prompt", "input"}, {"completion", "output"},
	{"input_cache_read", "cache_read"}, {"input_cache_write", "cache_write"}}

// listedPrice is what one row charges: the normal price, the prices of long
// requests, and which prices cannot be worked out. A row that does not state
// an input and an output price has none.
func listedPrice(pricing map[string]json.RawMessage) *seam.ModelListedPrice {
	price, ok := priceTier(pricing)
	if !ok {
		return nil
	}
	var overrides []map[string]json.RawMessage
	if raw, listed := stated(pricing, overridesKey); listed && json.Unmarshal(raw, &overrides) != nil {
		overrides = []map[string]json.RawMessage{{overridesKey: raw}}
	}
	conditional := map[string]string{}
	for _, override := range overrides {
		merged := map[string]json.RawMessage{}
		for _, from := range []map[string]json.RawMessage{pricing, override} {
			for key, raw := range from {
				merged[key] = raw
			}
		}
		tier, readable := priceTier(merged)
		above := positiveInt(override[minPromptKey])
		reason := overrideCondition(override)
		if reason == "" && above != nil && readable {
			tier.AboveInputTokens = *above
			price.Long = append(price.Long, tier)
			continue
		}
		if reason == "" {
			reason = seam.PriceConditionUnknown
		}
		for _, c := range pricedCategories {
			normal, _ := priceText(pricing[c.key])
			changed, ok := priceText(merged[c.key])
			if _, listed := stated(merged, c.key); listed && (!ok || changed != normal || !readable) {
				conditional[c.category] = reason
			}
		}
	}
	sort.Slice(price.Long, func(i, j int) bool { return price.Long[i].AboveInputTokens < price.Long[j].AboveInputTokens })
	for category, reason := range conditional {
		notApplied(&price, category, reason)
		for i := range price.Long {
			notApplied(&price.Long[i], category, reason)
		}
	}
	return &price
}

// overrideCondition names why an override's prices cannot be worked out: a
// condition other than the request's size. Empty when there is none.
func overrideCondition(override map[string]json.RawMessage) string {
	reason := ""
	for key := range override {
		switch key {
		case minPromptKey, "prompt", "completion", "input_cache_read", "input_cache_write", "image", "image_token", reasoningKey, requestKey:
		case "utc_start", "utc_end", "utc_days":
			if reason == "" {
				reason = seam.PriceDependsOnTime
			}
		default:
			if !otherPriceKeys[key] {
				return seam.PriceConditionUnknown
			}
		}
	}
	return reason
}

func priceTier(pricing map[string]json.RawMessage) (seam.ModelListedPrice, bool) {
	in, ok1 := priceText(pricing["prompt"])
	out, ok2 := priceText(pricing["completion"])
	if !ok1 || !ok2 {
		return seam.ModelListedPrice{}, false
	}
	tier := seam.ModelListedPrice{InputPerMillion: in, OutputPerMillion: out}
	for _, cache := range []struct {
		key, category string
		price         *string
	}{{"input_cache_read", "cache_read", &tier.CachedInputPerMillion}, {"input_cache_write", "cache_write", &tier.CacheWritePerMillion}} {
		raw, listed := stated(pricing, cache.key)
		if !listed {
			continue
		}
		if text, ok := priceText(raw); ok {
			*cache.price = text
		} else {
			notApplied(&tier, cache.category, seam.PriceUnreadable)
		}
	}
	if raw, listed := stated(pricing, reasoningKey); listed {
		if text, ok := priceText(raw); !ok || text != out {
			notApplied(&tier, "reasoning", seam.PriceReasoningDiffers)
		}
	}
	if raw, listed := stated(pricing, requestKey); listed {
		if text, ok := priceText(raw); !ok || text != "0" {
			notApplied(&tier, "request", seam.PriceRequestNotCounted)
		}
	}
	// Usage does not say how much of the input was a picture. A higher price
	// for it makes the input's cost a lower bound; any other makes it unknown.
	for _, key := range imageKeys {
		raw, listed := stated(pricing, key)
		if !listed {
			continue
		}
		text, ok := priceText(raw)
		image, okImage := new(big.Rat).SetString(text)
		input, okInput := new(big.Rat).SetString(in)
		switch {
		case ok && okImage && okInput && image.Cmp(input) == 0:
		case ok && okImage && okInput && image.Cmp(input) > 0:
			notApplied(&tier, "image", seam.PriceImageDiffers)
		default:
			notApplied(&tier, "input", seam.PriceImageDiffers)
		}
	}
	return tier, true
}

func notApplied(tier *seam.ModelListedPrice, category, reason string) {
	if tier.NotApplied == nil {
		tier.NotApplied = map[string]string{}
	}
	tier.NotApplied[category] = reason
}

// stated is a price field the row holds; null states nothing.
func stated(pricing map[string]json.RawMessage, key string) (json.RawMessage, bool) {
	raw, ok := pricing[key]
	return raw, ok && string(raw) != "null"
}
