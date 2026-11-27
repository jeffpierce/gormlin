package codex

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only the exact operation-local server is intercepted; unrelated native MCP
// observations keep their ordinary projection path.
func (h *hostDispatch) observeOwnMCP(msg InboundMessage) ([]hostMCPCall, bool) {
	if msg.Method == notifyMCPToolProgress {
		var p struct {
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && h.ownMCPItems[p.ItemID] {
			h.log.Debug("codex: operation-local MCP progress echo", "item_id", p.ItemID, "projection", "suppressed")
			return nil, true
		}
		return nil, false
	}
	if msg.Method != notifyItemStarted && msg.Method != notifyItemCompleted {
		return nil, false
	}
	var p struct {
		Item json.RawMessage `json:"item"`
	}
	var item struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Server    string          `json:"server"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(msg.Params, &p) != nil || json.Unmarshal(p.Item, &item) != nil || item.Type != itemTypeMCPToolCall || item.Server != hostMCPServerName {
		return nil, false
	}
	if msg.Method == notifyItemCompleted {
		delete(h.ownMCPItems, item.ID)
		h.mcpIntents.complete(item.ID)
		h.log.Debug("codex: operation-local MCP lifecycle echo", "item_id", item.ID,
			"tool", item.Tool, "method", msg.Method, "projection", "suppressed")
		return nil, true
	}
	var releasedTurn string
	if msg.Decision == managedbroker.ReleasedHostMCPIntent {
		releasedTurn = nativeTurnID(msg)
		if releasedTurn == "" || releasedTurn == h.session.ProviderTurnID || nativeThreadID(msg) != h.session.ProviderSessionID {
			h.log.Warn("codex: released host MCP intent coordinates invalid", "receipt", true, "item_id", item.ID, "tool", item.Tool)
			return nil, true
		}
	} else if item.ID != "" {
		h.ownMCPItems[item.ID] = true
	}
	matched, ready, err := h.mcpIntents.start(item.ID, item.Tool, item.Arguments, releasedTurn)
	if err != nil {
		h.log.Warn("codex: operation-local MCP intent was not joinable", "receipt", true,
			"item_id", item.ID, "tool", item.Tool, "method", msg.Method, "cause_type", "native_intent_invalid", "effect", "tool call will not be matched to its native item")
	} else {
		state := "awaiting_http_request"
		if ready {
			state = "joined_http_request"
		}
		h.log.Info("codex: operation-local MCP intent observed", "receipt", true,
			"thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID,
			"item_id", item.ID, "tool", item.Tool, "state", state, "call_ids", hostMCPCallIDs(matched), "old_turn_id", releasedTurn)
	}
	h.log.Debug("codex: operation-local MCP lifecycle echo", "item_id", item.ID,
		"tool", item.Tool, "method", msg.Method, "projection", "suppressed")
	return matched, true
}

func hostMCPCallIDs(calls []hostMCPCall) []string {
	ids := make([]string, 0, len(calls))
	for _, call := range calls {
		ids = append(ids, call.callID)
	}
	return ids
}

func (h *hostDispatch) cancelPendingMCPIntents(cause error) {
	if h.mcpIntents == nil {
		return
	}
	calls := h.mcpIntents.cancelPending()
	for _, call := range calls {
		if call.reply != nil {
			call.reply(nil, cause)
		}
	}
	if len(calls) > 0 {
		h.log.Info("codex: pending MCP requests settled without native intent", "receipt", true,
			"count", len(calls), "cause_type", "operation_cancelled")
	}
}

func (h *hostDispatch) pendingMCPIntentCount() int {
	if h.mcpIntents == nil {
		return 0
	}
	return h.mcpIntents.pendingCount()
}

func (h *hostDispatch) dispatchMatchedMCP(a *Adapter, calls []hostMCPCall, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) {
	for _, call := range calls {
		itemID := h.mcpIntents.claimedIntentID(call.callID)
		if oldTurn := h.mcpIntents.intents[itemID].releasedTurn; oldTurn != "" {
			h.answerUnjoinedMCP(call, managedbroker.ReleasedHostMCPIntent, "Codex sent this tool request for a released turn. Gormlin did not run it in the current turn.", itemID, oldTurn)
			continue
		}
		h.admitMCP(a, call, sink, seq, messageID)
	}
}
