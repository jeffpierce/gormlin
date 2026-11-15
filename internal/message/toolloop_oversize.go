package message

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// prepareToolCompleted measures the exact fully stamped payload retained by
// journalSink, including the error cause and causal envelope. The returned
// result is also the one used for canonical history and provider continuation.
func prepareToolCompleted(sink *sequencedSink, messageID seam.OpaqueID, call tools.ToolCall, result tools.ToolResult) (tools.ToolResult, seam.StreamEvent, bool) {
	ev := sink.stamp(toolCompletedEvent(nextSequence(sink), messageID, call, result))
	result, replaced := oversizeToolResult(call, result, ev)
	if replaced {
		replacement := toolCompletedEvent(ev.Sequence, messageID, call, result)
		replacement.Envelope = ev.Envelope
		replacement.StreamID = ev.StreamID
		ev = replacement
	}
	return result, ev, replaced
}

// Oversize or unencodable content becomes a recoverable named tool error,
// never truncated content or an increased frame limit.
func oversizeToolResult(call tools.ToolCall, result tools.ToolResult, event seam.StreamEvent) (tools.ToolResult, bool) {
	raw, err := json.Marshal(event)
	if err == nil && len(raw) <= seam.MaxJournalPayload {
		return result, false
	}
	msg := fmt.Sprintf("The %s result was %d bytes, over the %d byte (8 MiB) limit for one retained tool result, so it was not kept. Narrow the request (a smaller range, a more specific path or a tighter filter) and call the tool again.", call.Name, len(raw), seam.MaxJournalPayload)
	if err != nil {
		msg = "The tool result could not be encoded for retention. Correct the result format and call the tool again."
	}
	return tools.ToolResult{ToolCallID: call.ID, Content: msg, IsError: true}, true
}
