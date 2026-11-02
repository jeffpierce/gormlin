package anthropic

import (
	"encoding/json"
	"fmt"
)

// translateTools maps the request's tool definitions to Anthropic tool blocks,
// refusing a definition with no name or an invalid input schema.
func translateTools(value any) ([]apiTool, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("anthropic request: marshal tools: %w", err)
	}
	var definitions []struct {
		Name         string          `json:"name"`
		Description  string          `json:"description"`
		InputSchema  json.RawMessage `json:"input_schema"`
		DeferLoading bool            `json:"defer_loading"`
	}
	if err := json.Unmarshal(raw, &definitions); err != nil {
		return nil, refuseDetail("invalid_tool_definition", "decode tools: "+err.Error())
	}
	tools := make([]apiTool, 0, len(definitions))
	for i, definition := range definitions {
		if definition.Name == "" {
			return nil, refuseDetail("invalid_tool_definition", fmt.Sprintf("tool %d has empty name", i))
		}
		if len(definition.InputSchema) == 0 || !json.Valid(definition.InputSchema) {
			return nil, refuseDetail("invalid_tool_definition", fmt.Sprintf("tool %q has invalid input schema", definition.Name))
		}
		var root map[string]json.RawMessage
		_ = json.Unmarshal(definition.InputSchema, &root)
		for _, combinator := range []string{"oneOf", "anyOf", "allOf"} {
			if _, present := root[combinator]; present {
				return nil, refuseDetail("invalid_tool_definition", fmt.Sprintf("tool %q input schema has a top-level %s, which Anthropic rejects for the whole request; use one flat object with an action enum", definition.Name, combinator))
			}
		}
		tools = append(tools, apiTool{
			Name: definition.Name, Description: definition.Description,
			InputSchema: definition.InputSchema, DeferLoading: definition.DeferLoading,
		})
	}
	return tools, nil
}
