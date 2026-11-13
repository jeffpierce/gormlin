// Package contextcompact exposes controlled rollover and automatic summary
// preparation as one model-facing tool family.
package contextcompact

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "context_compact"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Request context compaction. controlled is preferred: provide a concise session_summary and handoff (each at most 64 KiB). The host applies its captured workspace .palace.toon route, then an optional configured profile and explicit role overrides. Without any profile route, the resolved scope must include both sessions and handoff roles, which are where closeout records are stored. The host records the request now and performs the handoff/new-conversation/bootstrap after this operation ends; a requested result is not completion. summarize asks the host to summarize the current operation before its next provider request. When this operation already saved a summary and no tool result or new input has reached it since, the result names that checkpoint and no second summary is made. Do not invoke summarize to start a new human turn.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["controlled","summarize"]},"session_summary":{"type":"string","minLength":1,"maxLength":65536},"handoff":{"type":"string","minLength":1,"maxLength":65536},"profile":{"type":"string","minLength":1,"maxLength":512,"description":"Configured role profile; the captured workspace profile is used when omitted."},"scope":{"type":"object","description":"Explicit roles override only matching workspace or profile roles. The resolved route must provide sessions and handoff.","properties":{"personal":{"type":"string"},"shared":{"type":"string"},"about":{"type":"string"},"project":{"type":"string"},"sessions":{"type":"string"},"handoff":{"type":"string"}},"additionalProperties":false}},"required":["action"],"additionalProperties":false}`),
	}
}
