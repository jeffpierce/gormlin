package seam

import (
	"strings"
	"unicode"
)

// ModelCapabilities are optional observations from the exact provider route.
// Missing support is unknown; explicit false is advisory, never eligibility.
type ModelCapabilities struct {
	Effort          *ModelEffortCapability   `json:"effort,omitempty"`
	Thinking        *ModelThinkingCapability `json:"thinking,omitempty"`
	InputModalities []string                 `json:"input_modalities,omitempty"`
	// OutputTokenLimit is the provider-listed maximum output (max_tokens) for
	// this exact model. Adapters lower a larger request to it and log the clamp.
	OutputTokenLimit *int64 `json:"output_token_limit,omitempty"`
	// ImageOutput says how this model on this route makes images, decided by
	// the build (never by the provider listing): ImageOutputAccountOptIn when
	// the route offers a provider-hosted image tool that the account must opt
	// in to (OpenAI Responses models). Empty means no image output is known.
	ImageOutput string `json:"image_output,omitempty"`
	// ToolCalling and Reasoning are listing observations from an
	// OpenAI-format host (supported_parameters). Nil is unknown: the picker
	// shows an unknown model, never hides it.
	ToolCalling *bool `json:"tool_calling,omitempty"`
	Reasoning   *bool `json:"reasoning,omitempty"`
}

// ModelListedPrice is the rate a host's own model listing states, as decimal
// USD strings per million tokens. It is data from the host, never a guess.
type ModelListedPrice struct {
	InputPerMillion  string `json:"input_per_million"`
	OutputPerMillion string `json:"output_per_million"`
	// CachedInputPerMillion and CacheWritePerMillion are empty when the host
	// states no such price; that is never read as the input price or as 0.
	CachedInputPerMillion string `json:"cached_input_per_million,omitempty"`
	CacheWritePerMillion  string `json:"cache_write_per_million,omitempty"`
	// NotApplied names, by pricing category, a price the host states that
	// cannot be worked out for a request (the Price... reasons).
	NotApplied map[string]string `json:"not_applied,omitempty"`
	// WeekdayPeakHours are the hours in which these prices are the least the
	// vendor charges. The reader checks the clock: a list is kept for hours.
	WeekdayPeakHours []PricingPeakHours `json:"weekday_peak_hours,omitempty"`
	// Long are the whole prices of requests with more than AboveInputTokens
	// input tokens, smallest first; AboveInputTokens is 0 on the normal price.
	AboveInputTokens int64              `json:"above_input_tokens,omitempty"`
	Long             []ModelListedPrice `json:"long,omitempty"`
}

// ImageOutputAccountOptIn: the route can offer hosted image generation for
// this model once the account opts in (Admin > Providers).
const ImageOutputAccountOptIn = "account_opt_in"

type ModelCapabilitySupport struct {
	Supported *bool `json:"supported,omitempty"`
}

type ModelEffortCapability struct {
	Supported *bool                             `json:"supported,omitempty"`
	Levels    map[string]ModelCapabilitySupport `json:"levels,omitempty"`
	Default   string                            `json:"default,omitempty"`
	Basis     *ModelEffortBasis                 `json:"basis,omitempty"`
}

type ModelThinkingCapability struct {
	Supported *bool                             `json:"supported,omitempty"`
	Types     map[string]ModelCapabilitySupport `json:"types,omitempty"`
	Values    []ModelThinkingValue              `json:"values,omitempty"`
	Default   *ModelThinkingValue               `json:"default,omitempty"`
}

// ModelThinkingValueType is how a provider-native thinking control is typed.
type ModelThinkingValueType string

const (
	ThinkingValueBoolean ModelThinkingValueType = "boolean"
	ThinkingValueString  ModelThinkingValueType = "string"
)

// ModelThinkingValue retains a provider-native thinking control without
// coercing booleans into strings. Type is exactly "boolean" or "string".
type ModelThinkingValue struct {
	Type  ModelThinkingValueType `json:"type"`
	Value string                 `json:"value"`
}

// ProviderDefaultEffort is an explicit configuration choice, not a native
// effort token. Existing saved values are never migrated to this choice.
const ProviderDefaultEffort = "provider_default"

// ValidReasoningEffort accepts native option tokens without a shipped enum.
// Bounds describe a setting token, not the capabilities of a model.
func ValidReasoningEffort(value string) bool {
	return value != "" && len(value) <= 128 && strings.TrimSpace(value) == value &&
		strings.IndexFunc(value, unicode.IsControl) < 0
}

func CloneModelCapabilities(src *ModelCapabilities) *ModelCapabilities {
	if src == nil {
		return nil
	}
	out := &ModelCapabilities{InputModalities: append([]string(nil), src.InputModalities...), ImageOutput: src.ImageOutput,
		ToolCalling: cloneCapabilityBool(src.ToolCalling), Reasoning: cloneCapabilityBool(src.Reasoning)}
	if src.OutputTokenLimit != nil {
		limit := *src.OutputTokenLimit
		out.OutputTokenLimit = &limit
	}
	if src.Effort != nil {
		out.Effort = &ModelEffortCapability{Supported: cloneCapabilityBool(src.Effort.Supported),
			Levels: cloneCapabilityMap(src.Effort.Levels), Default: src.Effort.Default, Basis: cloneEffortBasis(src.Effort.Basis)}
	}
	if src.Thinking != nil {
		out.Thinking = &ModelThinkingCapability{Supported: cloneCapabilityBool(src.Thinking.Supported),
			Types: cloneCapabilityMap(src.Thinking.Types), Values: append([]ModelThinkingValue(nil), src.Thinking.Values...)}
		if src.Thinking.Default != nil {
			value := *src.Thinking.Default
			out.Thinking.Default = &value
		}
	}
	return out
}

func cloneCapabilityBool(src *bool) *bool {
	if src == nil {
		return nil
	}
	value := *src
	return &value
}

func cloneCapabilityMap(src map[string]ModelCapabilitySupport) map[string]ModelCapabilitySupport {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]ModelCapabilitySupport, len(src))
	for name, support := range src {
		out[name] = ModelCapabilitySupport{Supported: cloneCapabilityBool(support.Supported)}
	}
	return out
}
