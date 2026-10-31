package message

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// appendNotRun answers every tool call that will not run, so no call is left
// without a result when the loop stops early.
func appendNotRun(parts []seam.ContentBlock, pending []tools.ToolCall, reason string) []seam.ContentBlock {
	for _, call := range pending {
		parts = append(parts, toolCallBlock(call), toolResultBlock(tools.ToolResult{ToolCallID: call.ID, Content: reason, IsError: true}))
	}
	return parts
}
