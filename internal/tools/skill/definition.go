package skill

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "skill"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Read the skill catalog. skill_list returns each skill's name and description; skill_load (name) returns that skill's SKILL.md text and directory. Files it references are relative to that directory and are not loaded for you. A skill's allowed-tools field is information only; it grants no tools.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","load"]},"name":{"type":"string","description":"Exact skill name; required for load and unused for list."}}}`),
	}
}
