package seam

import "encoding/json"

// ProviderToolProposal reads a provider's pre-execution tool request from the
// canonical stream event. It accepts current typed ToolCall blocks and older
// retained Data blocks, while refusing ambiguous or incomplete identities.
func ProviderToolProposal(event StreamEvent) (ToolCall, bool) {
	if event.EventType != StreamToolStarted || event.ToolEvent != nil ||
		event.Delta == nil || len(event.Delta.Blocks) != 1 {
		return ToolCall{}, false
	}
	block := event.Delta.Blocks[0]
	if block.Type != ContentBlockToolUse || (block.ToolCall != nil && len(block.Data) > 0) {
		return ToolCall{}, false
	}
	var call ToolCall
	if block.ToolCall != nil {
		call = *block.ToolCall
	} else {
		var legacy struct {
			ID        OpaqueID        `json:"tool_call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if len(block.Data) == 0 || json.Unmarshal(block.Data, &legacy) != nil {
			return ToolCall{}, false
		}
		call = ToolCall{ID: legacy.ID, Name: legacy.Name, Arguments: legacy.Arguments}
	}
	if call.ID == "" || call.Name == "" || len(call.Arguments) == 0 ||
		!json.Valid(call.Arguments) ||
		(event.ProviderItemID != nil && *event.ProviderItemID != string(call.ID)) {
		return ToolCall{}, false
	}
	return call, true
}
