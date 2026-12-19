package bridge

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/resultview"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Canonical parts take precedence over legacy Data encodings. Provider-specific
// payloads never need interpretation at the page boundary.
func canonicalToolDelta(ev seam.StreamEvent) (*seam.PageStreamDelta, bool) {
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
		return &seam.PageStreamDelta{ToolCallID: &callID, Name: &name, Arguments: argumentsOrNull(args),
			Action: &summary.Action, Target: &summary.Target}, true
	}
	if ev.Delta == nil {
		return nil, false
	}
	for _, block := range ev.Delta.Blocks {
		if ev.EventType == seam.StreamToolStarted && block.ToolCall != nil {
			call := block.ToolCall
			summary := tools.SummarizeToolCall(call.Name, call.Arguments)
			callID, name := string(call.ID), call.Name
			return &seam.PageStreamDelta{ToolCallID: &callID, Name: &name, Arguments: argumentsOrNull(call.Arguments),
				Action: &summary.Action, Target: &summary.Target}, true
		}
		if ev.EventType != seam.StreamToolCompleted || block.ToolResult == nil {
			continue
		}
		// A page holds every event of a running turn, so it gets the start of a
		// long output, as it does for a saved turn. The journal keeps the rest.
		shown := resultview.ToolResult(*block.ToolResult)
		result := &shown
		callID, isError := string(result.ToolCallID), result.IsError
		payload := &seam.PageStreamDelta{ToolCallID: &callID, DurationMS: result.DurationMS, IsError: &isError}
		// An error result still has ordered content. Preserve it for media and
		// partial observations instead of reducing a remote error to one string.
		if len(result.Metadata) > 0 {
			payload.ResultMetadata = result.Metadata
		}
		if len(result.StructuredContent) > 0 {
			payload.StructuredContent = result.StructuredContent
		}
		payload.OriginalResult = result.OriginalResult
		if result.IsError || ev.UnderlyingCause != nil {
			message := joinDeltaText(&result.Content)
			if message == "" && ev.UnderlyingCause != nil {
				message = ev.UnderlyingCause.Message
			}
			if message == "" {
				message = "The tool reported an error without text details."
			}
			payload.Error = &seam.PageToolError{Code: "tool-error", Message: message, Content: &result.Content}
		} else {
			payload.Result, _ = json.Marshal(result.Content)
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
