package seam

// CloneStandingAgentDefinition detaches the accepted/elected definition from
// readback and adapter projections, including every optional preference.
func CloneStandingAgentDefinition(value *StandingAgentDefinition) *StandingAgentDefinition {
	if value == nil {
		return nil
	}
	out := *value
	out.Persona = ClonePalaceInstructionRef(value.Persona)
	out.Role = ClonePalaceInstructionRef(value.Role)
	out.Model, out.Database = cloneAgentPreference(value.Model), cloneAgentPreference(value.Database)
	out.MaxTokens, out.ContextWindow = cloneAgentPreference(value.MaxTokens), cloneAgentPreference(value.ContextWindow)
	out.Temperature = cloneAgentPreference(value.Temperature)
	out.Thinking, out.ThinkingLevel = cloneAgentPreference(value.Thinking), cloneAgentPreference(value.ThinkingLevel)
	out.Effort = cloneAgentPreference(value.Effort)
	out.ResolvedInstructions = cloneAgentPreference(value.ResolvedInstructions)
	if value.Fallbacks != nil {
		fallbacks := append([]string{}, (*value.Fallbacks)...)
		out.Fallbacks = &fallbacks
	}
	if value.Source != nil {
		source := *value.Source
		out.Source = &source
	}
	return &out
}

func cloneAgentPreference[T any](value *T) *T {
	if value == nil {
		return nil
	}
	out := *value
	return &out
}
