package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errorToolResultFromError turns a host-side error into the model's error
// result without losing what the error was: the model reads cause.Error(), the
// unit event reads Failure (a seam.TypedError projected onto seam.Cause when
// one is in the chain, otherwise the Go type, text and unwrap chain).
//
// It also preserves the host's typed invocation cancellation in the result's
// canonical metadata. That says nothing about rollback or far-side effect
// termination.
func errorToolResultFromError(toolCallID string, cause error) ToolResult {
	var permissionErr *permissionResultError
	if errors.As(cause, &permissionErr) {
		result := permissionErr.result
		// A delayed navigation refusal is delivered on the next browser call.
		result.ToolCallID = toolCallID
		if result.Failure == nil {
			result.Failure = &Failure{Kind: FailureRefused, Cause: seam.Cause{Code: CodeToolPermissionDenied,
				Source: registrySource, Type: "permission_denied", Detail: result.Content}}
		}
		return result
	}
	result := errorToolResult(toolCallID, cause.Error())
	result.Failure = failureFromError(cause)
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
