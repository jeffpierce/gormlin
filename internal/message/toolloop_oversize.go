package message

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// oversizeToolResult returns a tool error naming the retention bound and the
// result size when the tool.completed event for result cannot fit in one
// journal frame. The model gets the cause and can narrow its request; the
// result is not truncated and the bound is not raised. The second return is
// false when the result fits and is returned unchanged.
func oversizeToolResult(call tools.ToolCall, result tools.ToolResult) (tools.ToolResult, bool) {
	block := toolResultBlock(result)
	// tool.completed carries the result twice: ToolEvent.Result and Delta.
	raw, err := json.Marshal(seam.StreamEvent{
		ToolEvent: &seam.ToolStreamPayload{ToolCallID: block.ToolResult.ToolCallID, Result: block.ToolResult},
		Delta:     &seam.Content{Blocks: []seam.ContentBlock{block}},
	})
	if err != nil || len(raw) <= seam.MaxJournalPayload {
		return result, false
	}
	msg := fmt.Sprintf("The %s result was %d bytes, over the %d byte (8 MiB) limit for one retained tool result, so it was not kept. "+
		"Narrow the request (a smaller range, a more specific path or a tighter filter) and call the tool again.",
		call.Name, len(raw), seam.MaxJournalPayload)
	return tools.ToolResult{ToolCallID: call.ID, Content: msg, IsError: true}, true
}
