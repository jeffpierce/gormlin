package codex

import (
	"encoding/json"
	"time"
)

const hostMCPIntentUnjoined = "host_mcp_intent_unjoined"
const hostMCPIntentUnjoinedMessage = "Gormlin could not match a tool request to the Codex turn."

func (h *hostDispatch) answerUnjoinedMCP(call hostMCPCall, cause, message, itemID, oldTurn string) {
	result := failedHostMCPResult(message)
	// cause is one of the fixed join codes, never provider input.
	result.StructuredContent = json.RawMessage(`{"cause_type":"` + cause + `"}`)
	waitMS := int64(0)
	if !call.receivedAt.IsZero() {
		waitMS = time.Since(call.receivedAt).Milliseconds()
	}
	h.log.Warn("codex: unadmitted host MCP request answered", "receipt", true,
		"thread_id", h.session.ProviderSessionID, "new_turn_id", h.session.ProviderTurnID,
		"old_turn_id", oldTurn, "item_id", itemID, "call_id", call.callID, "tool", call.tool,
		"wait_ms", waitMS, "cause_type", cause, "effect", "tool error returned without execution")
	call.reply(result, nil)
}

func (h *hostDispatch) settleUnjoinedMCPAtTerminal() int {
	if h.mcpIntents == nil {
		return 0
	}
	calls := h.mcpIntents.cancelPending()
	for range len(h.mcpCalls) {
		calls = append(calls, <-h.mcpCalls)
	}
	for _, call := range calls {
		h.answerUnjoinedMCP(call, hostMCPIntentUnjoined,
			hostMCPIntentUnjoinedMessage+" The turn completed before the request was admitted.", "", "")
	}
	return len(calls)
}
