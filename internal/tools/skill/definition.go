package skill

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "skill"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Read the immutable skill catalog captured for this accepted operation. action=list returns skill metadata; action=load returns the exact captured SKILL.md text for one exact name. Referenced resources remain relative to the returned directory and are not loaded automatically. allowed-tools is descriptive metadata, not tool authority.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","load"]},"name":{"type":"string","description":"Exact skill name; required for load and unused for list."}}}`),
	}
}
