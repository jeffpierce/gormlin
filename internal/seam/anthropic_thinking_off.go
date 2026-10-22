package seam

import "strings"

// AnthropicThinkingOff resolves an explicit "thinking off" preference for one
// Claude model at the effort that will be sent ("" means the provider
// default). It is the single definition the host's acceptance record and the
// Anthropic request codec share, so the receipt never claims an off switch the
// wire did not carry.
//
// form is the wire shape to send: "" (omit the thinking parameter), "disabled"
// or "between_tools". reason is "" when the preference is honoured; otherwise
// it is the closed reason it cannot be, and the model thinks anyway.
//
// Vendor rules (claude-api skill, "Thinking & Effort" table): omitting
// thinking means no thinking on Opus 4.8/4.7/4.6, Sonnet 4.6, Haiku 4.5 and
// older; Sonnet 5 accepts {type:"disabled"}; Opus 5 and Haiku 5.5 accept it
// only at effort high or below (their defaults qualify); Sonnet 5.5 rejects
// "disabled" and turns thinking off with {type:"between_tools"} at effort high
// or below; Opus 5.5, Fable and Mythos always think and reject both forms.
func AnthropicThinkingOff(model, effort string) (form, reason string) {
	family := anthropicModelFamily(model)
	highOrBelow := effort == "" || effort == "minimal" || effort == "low" || effort == "medium" || effort == "high"
	switch {
	case family == "claude-opus-5-5" || strings.HasPrefix(family, "claude-fable-") || strings.HasPrefix(family, "claude-mythos-"):
		return "", "model_thinking_always_on"
	case family == "claude-sonnet-5":
		return "disabled", ""
	case family == "claude-sonnet-5-5", family == "claude-opus-5", family == "claude-haiku-5-5":
		if !highOrBelow {
			return "", "thinking_off_requires_effort_high_or_below"
		}
		if family == "claude-sonnet-5-5" {
			return "between_tools", ""
		}
		return "disabled", ""
	case strings.HasPrefix(family, "claude-opus-4"), strings.HasPrefix(family, "claude-sonnet-4"),
		strings.HasPrefix(family, "claude-haiku-4"), strings.HasPrefix(family, "claude-3"):
		return "", ""
	}
	return "", "thinking_off_form_unknown_for_model"
}

// anthropicModelFamily drops a dated snapshot suffix (claude-opus-4-5-20251101
// is claude-opus-4-5) so a model id compares against its family.
func anthropicModelFamily(model string) string {
	if cut := len(model) - 9; cut > 0 && model[cut] == '-' {
		for _, r := range model[cut+1:] {
			if r < '0' || r > '9' {
				return model
			}
		}
		return model[:cut]
	}
	return model
}
