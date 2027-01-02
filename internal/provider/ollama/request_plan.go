package ollama

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// requestPlan carries every pre-send decision into request building, and the
// decisions back out to the "ollama request dispatch" receipt.
type requestPlan struct {
	tools       toolPlan
	window      contextWindowPlan
	temperature temperaturePlan
	standing    provider.StandingGuideSelection // set by the encode that builds the body
}

// gormlinDefaultTemperature is the shipped Admin temperature, from its one
// definition. Admin has no blank "model default" entry, so this value stands
// for "not chosen for Ollama"; Admin › General's Temperature help says so.
const gormlinDefaultTemperature = seam.DefaultGeneralTemperature

// temperaturePlan respects each Ollama model's own sampling default (its
// Modelfile temperature, else Ollama's 0.8). Gormlin sends a temperature only
// when the operator chose one: an agent's own setting, or an Admin value
// other than the shipped default.
type temperaturePlan struct {
	sent      *float64
	requested *float64
	model     *float64
	decision  string
}

func decideTemperature(req seam.DispatchRequest, facts dispatchFacts) temperaturePlan {
	plan := temperaturePlan{decision: "not_requested", model: facts.parameters.Temperature}
	if req.Temperature == nil {
		return plan
	}
	value := *req.Temperature
	plan.requested = &value
	switch {
	case req.AgentDefinition != nil && req.AgentDefinition.Temperature != nil:
		plan.sent, plan.decision = &value, "sent_agent_setting"
	case value != gormlinDefaultTemperature:
		plan.sent, plan.decision = &value, "sent_admin_setting"
	default:
		plan.decision = "model_default_gormlin_default_not_forced"
	}
	return plan
}

func (p temperaturePlan) logAttrs() []any {
	attrs := []any{"temperature_decision", p.decision}
	if p.sent != nil {
		attrs = append(attrs, "temperature_sent", *p.sent)
	}
	if p.requested != nil {
		attrs = append(attrs, "temperature_requested", *p.requested)
	}
	if p.model != nil {
		attrs = append(attrs, "model_temperature", *p.model)
	} else {
		attrs = append(attrs, "model_temperature", "not_set_or_not_observed")
	}
	return attrs
}

// options is the Ollama options object for this request, or nil.
func (p *requestPlan) options(req seam.DispatchRequest) map[string]any {
	options := map[string]any{}
	if req.MaxTokens > 0 {
		options["num_predict"] = req.MaxTokens
	}
	if p.temperature.sent != nil {
		options["temperature"] = *p.temperature.sent
	}
	if p.window.numCtx > 0 {
		options["num_ctx"] = p.window.numCtx
	}
	if len(options) == 0 {
		return nil
	}
	return options
}
