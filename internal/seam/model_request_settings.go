package seam

import (
	"fmt"
	"math"
)

// ModelRequestSettings is captured once at acceptance and retained in its
// durable frame. It remains unchanged through redispatch/recovery. Capability
// facts live on the accepted RouteModelCoordinate, with their observation.
type ModelRequestSettings struct {
	RequestedEffort     string   `json:"requested_effort"`
	Effort              string   `json:"effort"`
	EffortMode          string   `json:"effort_mode"`
	EffortSource        string   `json:"effort_source"`
	MaxTokens           int64    `json:"max_tokens"`
	Temperature         *float64 `json:"temperature,omitempty"`
	ContextWindowTokens *int64   `json:"context_window_tokens,omitempty"`
	Thinking            string   `json:"thinking,omitempty"`
	ThinkingDisposition string   `json:"thinking_disposition,omitempty"`
	ThinkingReason      string   `json:"thinking_reason,omitempty"`

	// ConfiguredEffort is what the chat/agent/Admin hierarchy asked for before
	// the concrete-effort rule chose from the model's levels. It is set only
	// when that rule ran, so a receipt shows what was asked next to what was sent.
	ConfiguredEffort       string `json:"configured_effort,omitempty"`
	ConfiguredEffortSource string `json:"configured_effort_source,omitempty"`
	// FullInputWindow says the model's full input window is used past its
	// price line: the conversation's own choice when it has made one, else the
	// selected account's switch, captured at acceptance (ApplyWindowPolicy).
	// False keeps the price-line cap. WindowChoice is the conversation's own
	// choice (WindowChoice*, empty when not chosen) and FullInputWindowSource
	// names which rule set FullInputWindow (WindowSource*).
	FullInputWindow       bool   `json:"full_input_window,omitempty"`
	WindowChoice          string `json:"window_choice,omitempty"`
	FullInputWindowSource string `json:"full_input_window_source,omitempty"`
	// ImageGeneration is the selected account's opt-in to OpenAI hosted image
	// generation, captured at acceptance (ApplyAccountRequestPolicies). False
	// offers no image tool and tells the model the Admin path.
	ImageGeneration bool `json:"image_generation,omitempty"`
}

// CaptureAcceptedModelRequestSettings resolves the standing-agent request
// overrides once, alongside the Admin defaults. Effort resolves from the
// current chat override, then the elected agent, then the Admin default.
func CaptureAcceptedModelRequestSettings(settings GeneralSettings, agent *StandingAgentDefinition, chatOverride ...string) (*ModelRequestSettings, error) {
	return CaptureAcceptedModelRequestSettingsFor(settings, agent, nil, chatOverride...)
}

// CaptureAcceptedModelRequestSettingsFor additionally applies the concrete
// effort rule (ResolveConcreteEffort) when advertised is non-nil: the effort
// sent is always one of the model's levels, or nothing when it has none.
// Passing nil keeps the legacy chat -> agent -> Admin resolution (Ollama,
// whose thinking control is resolved by its own adapter, and budget previews).
func CaptureAcceptedModelRequestSettingsFor(settings GeneralSettings, agent *StandingAgentDefinition, advertised *AdvertisedEffort, chatOverride ...string) (*ModelRequestSettings, error) {
	chat := ""
	if len(chatOverride) > 0 {
		chat = chatOverride[0]
	}
	return CaptureAcceptedModelRequestSettingsPool(settings, agent, advertised, chat, ResolvedEffort{})
}

// CaptureAcceptedModelRequestSettingsPool is the capture with a route-pool
// effort: the member's fixed level (source "pool") or the chooser's tier level
// (source "auto"). It sits between the chat override and the agent effort, so a
// pinned chat effort still wins, and ResolveConcreteEffort clamps it to the
// levels the chosen model advertises. An empty pool effort changes nothing.
func CaptureAcceptedModelRequestSettingsPool(settings GeneralSettings, agent *StandingAgentDefinition, advertised *AdvertisedEffort, chat string, pool ResolvedEffort) (*ModelRequestSettings, error) {
	out := CaptureModelRequestSettings(settings)
	if agent != nil {
		if agent.MaxTokens != nil {
			if *agent.MaxTokens < 1 {
				return nil, fmt.Errorf("standing-agent maxTokens must be positive")
			}
			out.MaxTokens = int64(*agent.MaxTokens)
		}
		if agent.ContextWindow != nil {
			if *agent.ContextWindow < 1 {
				return nil, fmt.Errorf("standing-agent contextWindow must be positive")
			}
			window := int64(*agent.ContextWindow)
			out.ContextWindowTokens = &window
		}
		if agent.Temperature != nil {
			if math.IsNaN(*agent.Temperature) || math.IsInf(*agent.Temperature, 0) || *agent.Temperature < 0 || *agent.Temperature > 2 {
				return nil, fmt.Errorf("standing-agent temperature must be a finite number from 0 to 2")
			}
			temperature := *agent.Temperature
			out.Temperature = &temperature
		}
		if agent.Thinking != nil {
			out.Thinking = *agent.Thinking
		}
	}
	agentEffort, agentThinkingLevel := "", ""
	if agent != nil {
		if agent.Effort != nil {
			agentEffort = *agent.Effort
		}
		if agent.ThinkingLevel != nil {
			agentThinkingLevel = *agent.ThinkingLevel
		}
	}
	inherited := ResolveEffort("", agentEffort, agentThinkingLevel, settings.ThinkingLevel)
	if pool.Value != "" {
		inherited = pool
	}
	effort := inherited
	if chat != "" {
		effort = ResolvedEffort{Value: chat, Source: "chat"}
	}
	if advertised != nil {
		out.ConfiguredEffort, out.ConfiguredEffortSource = effort.Value, effort.Source
		effort = ResolveConcreteEffort(*advertised, chat, inherited)
	}
	out.RequestedEffort, out.EffortSource = effort.Value, effort.Source
	if effort.Value == "" || effort.Value == ProviderDefaultEffort {
		out.Effort, out.EffortMode = "", ModelEffortProviderDefault
	} else {
		out.Effort, out.EffortMode = effort.Value, ModelEffortExplicit
	}
	out.ThinkingDisposition = "not_requested"
	if out.Thinking != "" {
		out.ThinkingDisposition, out.ThinkingReason = "not_applied", "provider_wire_not_qualified"
	}
	return out, nil
}

const (
	ModelEffortExplicit        = "explicit"
	ModelEffortProviderDefault = "provider_default"
)

func CaptureModelRequestSettings(settings GeneralSettings) *ModelRequestSettings {
	temperature := settings.Temperature
	out := &ModelRequestSettings{RequestedEffort: settings.ThinkingLevel, Effort: settings.ThinkingLevel,
		EffortMode: ModelEffortExplicit, MaxTokens: settings.MaxTokens, Temperature: &temperature}
	if settings.ThinkingLevel == ProviderDefaultEffort || settings.ThinkingLevel == "" {
		out.Effort, out.EffortMode = "", ModelEffortProviderDefault
	}
	return out
}

func CloneModelRequestSettings(src *ModelRequestSettings) *ModelRequestSettings {
	if src == nil {
		return nil
	}
	out := *src
	if src.Temperature != nil {
		temperature := *src.Temperature
		out.Temperature = &temperature
	}
	if src.ContextWindowTokens != nil {
		window := *src.ContextWindowTokens
		out.ContextWindowTokens = &window
	}
	return &out
}
