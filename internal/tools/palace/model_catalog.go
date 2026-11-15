package palace

import "github.com/jeffpierce/gormlin/internal/tools"

// ModelFacingDefinitions keeps one Palace entry in provider catalogs while
// legacy handlers remain mounted for compatibility dispatch on every surface.
func ModelFacingDefinitions(registered []tools.ToolDefinition) []tools.ToolDefinition {
	consolidated := false
	for _, definition := range registered {
		if definition.Name == FamilyName {
			consolidated = true
			break
		}
	}
	if !consolidated {
		return registered
	}
	out := make([]tools.ToolDefinition, 0, len(registered))
	for _, definition := range registered {
		if !IsLegacyFamily(definition.Name) {
			out = append(out, definition)
		}
	}
	return out
}
