package seam

import (
	"encoding/json"
	"time"
)

// ToolStreamPayload is the typed payload carried by a tool.* StreamEvent. Only
// the fields relevant to EventType are populated:
//   - StreamToolStarted:   ToolCallID, Name, Arguments
//   - StreamToolProgress:  ToolCallID, Note
//   - StreamToolCompleted: ToolCallID, Result (or Error), Duration
type ToolStreamPayload struct {
	// ToolCallID matches the ToolCall.ID this event reports on; present on all
	// three tool.* event types.
	ToolCallID OpaqueID `json:"tool_call_id"`
	// Name is the tool name, present on tool.started.
	Name string `json:"name,omitempty"`
	// Arguments is the provider-supplied argument payload, present on
	// tool.started.
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// Note is a free-text progress note, present on tool.progress.
	Note string `json:"note,omitempty"`
	// Result is the tool outcome, present on a successful tool.completed.
	Result *ToolResult `json:"result,omitempty"`
	// Error is the typed failure on a failed tool.completed, instead of Result.
	Error *TypedError `json:"error,omitempty"`
	// Duration is how long the tool call took, present on tool.completed.
	Duration time.Duration `json:"duration,omitempty"`
	// Status marks a provider status card (an HTTP retry, a native retry, a plan, a compaction or
	// warning notice) that rides the tool card lifecycle so the user sees it
	// live. It is never a tool that ran: frame-based tool counts and harness
	// recovery text skip it, and transcripts never retain it.
	Status bool `json:"status,omitempty"`
}
