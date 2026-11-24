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
		Description: "Compact this conversation's context. compact_controlled (preferred) takes a concise session_summary and handoff (each up to 64 KiB); after this turn ends the host saves them to the Palace sessions and handoff databases and this same chat continues from the handoff: the handoff replaces the earlier history in your context and a native provider thread starts fresh, while the conversation, its tab, goal and inbox stay as they are (a work invocation continues in a successor conversation instead). The databases come from the workspace .palace.toon, then profile, then scope. compact_summarize has the host summarize this operation before its next model request; if nothing new has arrived since the last summary, it returns that checkpoint instead. Do not use summarize to start a new human turn.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["controlled","summarize"]},"session_summary":{"type":"string","minLength":1,"maxLength":65536},"handoff":{"type":"string","minLength":1,"maxLength":65536},"profile":{"type":"string","minLength":1,"maxLength":512,"description":"Configured role profile; the captured workspace profile is used when omitted."},"scope":{"type":"object","description":"Overrides the named roles only; sessions and handoff must resolve.","properties":{"personal":{"type":"string"},"shared":{"type":"string"},"about":{"type":"string"},"project":{"type":"string"},"sessions":{"type":"string"},"handoff":{"type":"string"}},"additionalProperties":false}},"required":["action"],"additionalProperties":false}`),
	}
}
