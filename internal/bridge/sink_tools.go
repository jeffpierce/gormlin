package bridge

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Canonical parts take precedence over legacy Data encodings. Provider-specific
// payloads never need interpretation at the page boundary.
func canonicalToolDelta(ev seam.StreamEvent) (map[string]any, bool) {
	if ev.EventType == seam.StreamToolStarted && ev.ToolEvent != nil {
		callID, name, args := string(ev.ToolEvent.ToolCallID), ev.ToolEvent.Name, ev.ToolEvent.Arguments
		if ev.Delta != nil {
			for _, block := range ev.Delta.Blocks {
				if block.ToolCall == nil {
					continue
				}
				call := block.ToolCall
				if callID == "" {
					callID = string(call.ID)
				}
				if name == "" {
					name = call.Name
				}
				if toolArgumentScore(call.Arguments) > toolArgumentScore(args) {
					args = call.Arguments
				}
			}
		}
		legacy := decodeToolBlock(ev)
		if callID == "" {
			callID = firstNonEmpty(legacy.ToolCallID, legacy.ID, legacy.ItemID, providerItem(ev))
		}
		if name == "" {
			name = firstNonEmpty(legacy.Name, legacy.Tool, legacy.Type)
		}
		legacyArgs := legacy.Arguments
		if len(legacyArgs) == 0 && legacy.Command != "" {
			legacyArgs, _ = json.Marshal(legacy.Command)
		}
		if toolArgumentScore(legacyArgs) > toolArgumentScore(args) {
			args = legacyArgs
		}
		summary := tools.SummarizeToolCall(name, args)
		return map[string]any{"tool_call_id": callID, "name": name,
			"arguments": args, "action": summary.Action, "target": summary.Target}, true
	}
	if ev.Delta == nil {
		return nil, false
	}
	for _, block := range ev.Delta.Blocks {
		if ev.EventType == seam.StreamToolStarted && block.ToolCall != nil {
			call := block.ToolCall
			summary := tools.SummarizeToolCall(call.Name, call.Arguments)
			return map[string]any{
				"tool_call_id": string(call.ID), "name": call.Name, "arguments": call.Arguments,
				"action": summary.Action, "target": summary.Target,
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

func toolArgumentScore(raw json.RawMessage) int {
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) == nil {
		return len(values)
	}
	if len(raw) == 0 {
		return 0
	}
	return 1
}

func rawToolArguments(value any) json.RawMessage {
	if raw, ok := value.(json.RawMessage); ok {
		return raw
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}
