package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// Canonical parts take precedence over legacy Data encodings. Provider-specific
// payloads never need interpretation at the page boundary.
func canonicalToolDelta(ev seam.StreamEvent) (map[string]any, bool) {
	if ev.Delta == nil {
		return nil, false
	}
	for _, block := range ev.Delta.Blocks {
		if ev.EventType == seam.StreamToolStarted && block.ToolCall != nil {
			call := block.ToolCall
			return map[string]any{
				"tool_call_id": string(call.ID), "name": call.Name, "arguments": call.Arguments,
			}, true
		}
		if ev.EventType != seam.StreamToolCompleted || block.ToolResult == nil {
			continue
		}
		result := block.ToolResult
		payload := map[string]any{"tool_call_id": string(result.ToolCallID), "duration_ms": result.DurationMS}
		// An error result still has ordered content. Preserve it for media and
		// partial observations instead of reducing a remote error to one string.
		payload["is_error"] = result.IsError
		if len(result.Metadata) > 0 {
			payload["result_metadata"] = result.Metadata
		}
		if len(result.StructuredContent) > 0 {
			payload["structured_content"] = result.StructuredContent
		}
		if result.OriginalResult != nil {
			payload["original_result"] = result.OriginalResult
		}
		if result.IsError || ev.UnderlyingCause != nil {
			message := joinDeltaText(&result.Content)
			if message == "" && ev.UnderlyingCause != nil {
				message = ev.UnderlyingCause.Message
			}
			if message == "" {
				message = "The tool reported an error without text details."
			}
			payload["error"] = map[string]any{"code": "tool-error", "message": message, "content": result.Content}
		} else {
			payload["result"] = result.Content
		}
		return payload, true
	}
	return nil, false
}
