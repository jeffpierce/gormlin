package ollama

import "github.com/jeffpierce/gormlin/internal/seam"

type thinkEncodingDecision struct {
	requested          string
	valueType          string
	value              any
	defaultValueType   string
	defaultValue       any
	encoded            bool
	providerDefault    bool
	defaultObserved    bool
	capabilityObserved bool
	cause              string
}

func ollamaThinkRequest(requested string, model *seam.RouteModelCoordinate) any {
	decision := decideOllamaThink(requested, model)
	if !decision.encoded {
		return nil
	}
	return decision.value
}

func decideOllamaThink(requested string, model *seam.RouteModelCoordinate) thinkEncodingDecision {
	decision := thinkEncodingDecision{
		requested: requested, providerDefault: true, cause: "requested_value_not_advertised",
	}
	if requested == "" || requested == seam.ProviderDefaultEffort {
		decision.cause = "provider_default_requested"
		return decision
	}
	if model == nil || model.Capabilities == nil || model.Capabilities.Thinking == nil {
		decision.cause = "thinking_capability_unavailable"
		return decision
	}
	decision.capabilityObserved = true
	if advertisedDefault := model.Capabilities.Thinking.Default; advertisedDefault != nil {
		decision.defaultObserved = true
		switch advertisedDefault.Type {
		case "boolean":
			decision.defaultValueType = "boolean"
			decision.defaultValue = advertisedDefault.Value == "true"
		case "string":
			decision.defaultValueType = "string"
			decision.defaultValue = advertisedDefault.Value
		}
	}
	matchedUnsupportedType := false
	for _, advertised := range model.Capabilities.Thinking.Values {
		if advertised.Value != requested {
			continue
		}
		switch advertised.Type {
		case "boolean":
			decision.valueType = "boolean"
			decision.value = advertised.Value == "true"
		case "string":
			decision.valueType = "string"
			decision.value = advertised.Value
		default:
			matchedUnsupportedType = true
			continue
		}
		decision.encoded = true
		decision.providerDefault = false
		decision.cause = "exact_advertised_value"
		return decision
	}
	if matchedUnsupportedType {
		decision.cause = "advertised_value_type_unencodable"
	}
	return decision
}
