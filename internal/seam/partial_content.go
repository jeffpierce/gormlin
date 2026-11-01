package seam

import (
	"fmt"
	"strings"
)

// ReasonSafetyRefusal is the UnderlyingCause.Reason of a reply a provider's
// safety classifier stopped (Anthropic stop_reason "refusal"). The provider
// directs that the partial output be discarded, so it is never retained as
// replayable assistant history.
const ReasonSafetyRefusal = "safety_refusal"

// RetainedInterruptedContent preserves observed work and marks missing tool outcomes honestly.
func RetainedInterruptedContent(blocks []ContentBlock, calls []ToolCall, failure TypedError) Content {
	result := append([]ContentBlock(nil), blocks...)
	refused := failure.UnderlyingCause.Reason == ReasonSafetyRefusal
	if refused {
		result = withoutRefusedReply(result)
	}
	knownCalls := make(map[OpaqueID]bool)
	answered := make(map[OpaqueID]bool)
	toolNames := make(map[OpaqueID]string)
	var callOrder []OpaqueID
	for _, block := range result {
		if block.Type == ContentBlockToolUse && block.ToolCall != nil {
			toolNames[block.ToolCall.ID] = block.ToolCall.Name
			if !knownCalls[block.ToolCall.ID] {
				callOrder = append(callOrder, block.ToolCall.ID)
				knownCalls[block.ToolCall.ID] = true
			}
		}
		if block.Type == ContentBlockToolResult && block.ToolResult != nil {
			answered[block.ToolResult.ToolCallID] = true
		}
	}
	for _, call := range calls {
		if toolNames[call.ID] == "" {
			toolNames[call.ID] = call.Name
		}
		if !knownCalls[call.ID] {
			result = append(result, ContentBlock{Type: ContentBlockToolUse, ToolCall: &call})
			callOrder = append(callOrder, call.ID)
			knownCalls[call.ID] = true
		}
	}
	var interruptedTools []string
	for _, id := range callOrder {
		if answered[id] {
			continue
		}
		interruptedTools = append(interruptedTools, toolNames[id])
		message := "Tool call ended before a result was retained."
		result = append(result, ContentBlock{Type: ContentBlockToolResult, ToolResult: &ToolResult{
			ToolCallID: id, Content: TextContent(message), IsError: true,
		}})
	}
	var note string
	switch failure.Code {
	case CodeCancelled:
		// Cancellation is an operation outcome, presented in the message heading.
		// Keep observed content without inserting host prose into the response.
		return Content{Blocks: result}
	case CodeStreamTerminalLost, CodeUnsafeRetry:
		if failure.UnderlyingCause.Type == "host_stopped_during_turn" && len(interruptedTools) > 0 {
			note = interruptedToolNotice(interruptedTools)
		} else {
			note = "The provider stopped before its final result was received. The work above is kept and the request will not be replayed."
		}
	default:
		cause := failure.UnderlyingCause.Type
		if cause == "" {
			cause = "cause_not_reported"
		}
		switch {
		case refused:
			note = fmt.Sprintf("This turn ended with %s (%s). The refused partial reply was discarded.", failure.Code, cause)
			if len(result) > 0 {
				note += " The completed work above is kept."
			}
		case len(result) == 0:
			note = fmt.Sprintf("This turn ended with %s (%s) before any reply arrived.", failure.Code, cause)
		default:
			note = fmt.Sprintf("This turn ended with %s (%s). The completed work above is kept.", failure.Code, cause)
		}
	}
	// The transcript renderer coalesces adjacent text blocks. Keep this host
	// notice visibly separate from retained assistant text without rewriting
	// that historical/partial content.
	result = append(result, ContentBlock{Type: ContentBlockText, Text: "\n\n" + note})
	return Content{Blocks: result}
}

func interruptedToolNotice(names []string) string {
	if len(names) > 3 {
		names = names[:3]
	}
	for i, name := range names {
		if strings.TrimSpace(name) == "" {
			names[i] = "tool"
		}
	}
	if len(names) == 1 && names[0] == "exec" {
		return "Gormlin stopped while exec was running; the command's result is unknown and it was not run again."
	}
	if len(names) == 1 {
		return fmt.Sprintf("Gormlin stopped while %s was running; its result is unknown and it was not run again.", names[0])
	}
	return fmt.Sprintf("Gormlin stopped while %s were running; their results are unknown and they were not run again.", strings.Join(names, ", "))
}

// withoutRefusedReply drops the refused reply's own text and reasoning: the
// trailing run after the last tool exchange. Earlier tool rounds of the same
// operation completed before the refusal and stay.
func withoutRefusedReply(blocks []ContentBlock) []ContentBlock {
	end := len(blocks)
	for end > 0 && (blocks[end-1].Type == ContentBlockText || blocks[end-1].Type == ContentBlockReasoning) {
		end--
	}
	return blocks[:end]
}
