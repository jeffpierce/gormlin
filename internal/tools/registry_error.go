package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserve the host's typed invocation cancellation before the error becomes
// display text. This says nothing about rollback or far-side effect termination.
func errorToolResultFromError(toolCallID string, cause error) ToolResult {
	var permissionErr *permissionResultError
	if errors.As(cause, &permissionErr) {
		return permissionErr.result
	}
	result := errorToolResult(toolCallID, cause.Error())
	if !errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return result
	}
	metadata, _ := json.Marshal(map[string]any{"gormlin_tool_termination": map[string]string{
		"source": "internal/tools.Registry", "tool_call_id": toolCallID,
		"outcome": "cancelled", "code": "ERR-TOOL-CANCELLED",
	}})
	result.Canonical = &seam.ToolResult{ToolCallID: seam.OpaqueID(toolCallID),
		Content: seam.TextContent(result.Content), IsError: result.IsError, Metadata: metadata}
	return result
}
