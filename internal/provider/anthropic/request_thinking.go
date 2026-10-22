package anthropic

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type thinkingConfig struct {
	Type         string        `json:"type"`
	Display      string        `json:"display,omitempty"`
	BudgetTokens int           `json:"budget_tokens,omitempty"`
	BlockBinding *blockBinding `json:"block_binding,omitempty"`
}

// blockBinding is the preserved-thinking control (beta
// thinking-binding-controls-2026-08-01). It is only ever set on a replay after
// Anthropic itself named an invalidated thinking block; see thinking_binding.go.
type blockBinding struct {
	PrefixMismatchBehavior string `json:"prefix_mismatch_behavior"`
}

type outputConfig struct {
	Effort string `json:"effort"`
}

// ThinkingDecision says which thinking wire shape this request carries and why.
// Mode is "adaptive", "enabled" (a budget_tokens request for models that only
// accept budget thinking), "disabled" or "between_tools" (a model's own off
// form), or "none" (no thinking parameter). NotApplied says the requested
// preference did not reach the wire as asked; Reason names why.
type ThinkingDecision struct {
	Mode         string
	BudgetTokens int
	Reason       string
	Requested    string
	NotApplied   bool
}

func textPointer(value string) *string { return &value }

// thinkingTypeSupport reads one advertised thinking type: true, false, or
// unknown (nil) when the route did not say.
func thinkingTypeSupport(capabilities *seam.ModelCapabilities, kind string) *bool {
	if capabilities == nil || capabilities.Thinking == nil {
		return nil
	}
	if capabilities.Thinking.Supported != nil && !*capabilities.Thinking.Supported {
		no := false
		return &no
	}
	entry, ok := capabilities.Thinking.Types[kind]
	if !ok {
		return nil
	}
	return entry.Supported
}

func isTrue(value *bool) bool  { return value != nil && *value }
func isFalse(value *bool) bool { return value != nil && !*value }

func supportsAdaptiveThinking(capabilities *seam.ModelCapabilities) bool {
	return isTrue(thinkingTypeSupport(capabilities, "adaptive"))
}

func adaptiveThinkingExplicitlyUnsupported(capabilities *seam.ModelCapabilities) bool {
	return isFalse(thinkingTypeSupport(capabilities, "adaptive"))
}

// decideThinking applies the thinking preference to this exact model. Default
// (no preference): adaptive where the route reports it, budget thinking where
// the route reports only {type: enabled} (Haiku 4.5, Sonnet 4.5, Opus 4.5),
// nothing when the route reports neither. An explicit "adaptive", "on" or "max"
// asks for thinking even when support is unknown; "off" sends the model's own
// off form (seam.AnthropicThinkingOff) or is recorded as not applied where the
// model always thinks. Any other legacy value is treated as no preference and
// named in the decision reason. effort is the effort that will be sent.
// A context summary never gets budget thinking: its output reserve is fixed
// and budget_tokens would take half of it (request_summary.go).
func decideThinking(input RequestInput, maxTokens int, effort string) ThinkingDecision {
	requested := ""
	if input.RequestSettings != nil {
		requested = input.RequestSettings.Thinking
	}
	if input.Purpose == ContextSummaryPurpose || input.ContextSummaryRetry {
		requested = "off"
	}
	adaptive := thinkingTypeSupport(input.Capabilities, "adaptive")
	enabled := thinkingTypeSupport(input.Capabilities, "enabled")
	decision := ThinkingDecision{Mode: "none", Requested: requested}
	budget := func(reason string) ThinkingDecision {
		decision.NotApplied = requested != ""
		if input.Purpose == ContextSummaryPurpose {
			decision.Reason = "context_summary_no_budget_thinking"
			return decision
		}
		value := thinkingBudget(input, requested, maxTokens)
		if value == 0 {
			decision.Reason = "max_tokens_below_budget_thinking_minimum"
			return decision
		}
		decision.Mode, decision.BudgetTokens, decision.Reason, decision.NotApplied = "enabled", value, reason, false
		return decision
	}
	switch requested {
	case "off":
		form, reason := seam.AnthropicThinkingOff(input.Model, effort)
		if reason != "" {
			decision.Reason, decision.NotApplied = reason, true
			return decision
		}
		if form != "" {
			decision.Mode = form
		}
		decision.Reason = "agent_thinking_off"
		return decision
	case "adaptive", "on", "max":
		switch {
		case !isFalse(adaptive):
			decision.Mode, decision.Reason = "adaptive", "agent_thinking_requested"
		case isTrue(enabled):
			return budget("agent_thinking_requested_budget_only_model")
		default:
			decision.Reason, decision.NotApplied = "route_reported_thinking_unsupported", true
		}
		return decision
	}
	switch {
	case isTrue(adaptive):
		decision.Mode, decision.Reason = "adaptive", "route_reported_adaptive"
	case isTrue(enabled):
		return budget("route_reported_budget_thinking_only")
	case input.Capabilities == nil || input.Capabilities.Thinking == nil:
		decision.Reason = "thinking_capability_unobserved"
	default:
		decision.Reason = "route_reported_no_thinking_type"
	}
	if requested != "" {
		decision.Reason, decision.NotApplied = "agent_thinking_value_unrecognized:"+decision.Reason, true
	}
	return decision
}

// thinkingBudget sizes budget_tokens from the requested effort. The budget is a
// ceiling, never more than half the reply's max_tokens (so the answer keeps
// room), at least Anthropic's 1024 minimum, and always below max_tokens. Zero
// means the reply is too small for budget thinking.
func thinkingBudget(input RequestInput, requested string, maxTokens int) int {
	effort := ""
	if input.RequestSettings != nil {
		effort = input.RequestSettings.RequestedEffort
	}
	value := 32000
	switch {
	case requested == "max" || effort == "max" || effort == "xhigh":
		value = 64000
	case effort == "low" || effort == "minimal":
		value = 4096
	case effort == "medium":
		value = 16000
	}
	if half := maxTokens / 2; value > half {
		value = half
	}
	if value < 1024 {
		value = 1024
	}
	if value >= maxTokens {
		return 0
	}
	return value
}

func thinkingAndEffort(input RequestInput, maxTokens int) (*thinkingConfig, *outputConfig, ThinkingDecision, EffortDecision, error) {
	if input.Binding.VendorModelID != "" && input.Binding.VendorModelID != input.Model {
		return nil, nil, ThinkingDecision{}, EffortDecision{}, fmt.Errorf("anthropic request model differs from routed binding")
	}
	effort := input.Effort
	if input.RequestSettings != nil {
		effort = input.RequestSettings.Effort
		if input.RequestSettings.EffortMode == seam.ModelEffortProviderDefault ||
			input.RequestSettings.RequestedEffort == seam.ProviderDefaultEffort {
			effort = ""
		}
	}
	if effort == seam.ProviderDefaultEffort {
		effort = ""
	}
	requestedEffort := effort
	if input.Purpose == ContextSummaryPurpose {
		effort = lowestAnthropicEffort(input, effort)
	}
	decision := decideThinking(input, maxTokens, effort)
	var thinking *thinkingConfig
	switch decision.Mode {
	case "adaptive":
		thinking = &thinkingConfig{Type: "adaptive", Display: "summarized"}
	case "enabled":
		thinking = &thinkingConfig{Type: "enabled", BudgetTokens: decision.BudgetTokens}
	case "disabled", "between_tools":
		thinking = &thinkingConfig{Type: decision.Mode}
	}
	effortDecision := summaryEffort(input, requestedEffort, effort)
	if effortDecision.Sent == "" {
		return thinking, nil, decision, effortDecision, nil
	}
	return thinking, &outputConfig{Effort: effortDecision.Sent}, decision, effortDecision, nil
}

// Thinking summaries and encrypted state remain one exact provider part.
// Replaying an unsigned summary as ordinary text would break the tool loop.
func translateThinkingPart(block seam.ContentBlock, binding seam.BindingCoordinate) (apiContentBlock, error) {
	p := block.ProviderPart
	if p == nil || !completeAssistantBinding(binding) || !p.Matches(binding) || p.Signature == "" || len(p.Signature) > 256<<10 {
		return apiContentBlock{}, refuseDetail("reasoning_binding_mismatch", "thinking continuation is unsigned or scoped to another route")
	}
	switch p.Format {
	case seam.AnthropicThinkingSignatureV1:
		return apiContentBlock{Type: "thinking", Thinking: textPointer(block.Text), Signature: p.Signature}, nil
	case seam.AnthropicRedactedThinkingV1:
		if block.Text != "" {
			return apiContentBlock{}, refuseDetail("invalid_reasoning_continuation", "redacted thinking cannot carry display text")
		}
		return apiContentBlock{Type: "redacted_thinking", Data: p.Signature}, nil
	default:
		return apiContentBlock{}, refuseDetail("unsupported_reasoning_block", fmt.Sprintf("unsupported Anthropic thinking part format %q", p.Format))
	}
}
