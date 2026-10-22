package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type hostCallParams struct {
	ThreadID  string          `json:"threadId"`
	TurnID    string          `json:"turnId"`
	CallID    string          `json:"callId"`
	Namespace string          `json:"namespace"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func (h *hostDispatch) request(a *Adapter, msg InboundMessage, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) error {
	reply := func(value *hostCallCompletion, err error) {
		if err != nil {
			msg.Reply(nil, err)
			return
		}
		if value.dynamic == nil {
			msg.Reply(nil, fmt.Errorf("dynamic host tool reply unavailable"))
			return
		}
		msg.Reply(*value.dynamic, nil)
	}
	if msg.Reply == nil {
		return h.reject("request_unqualified")
	}
	var p hostCallParams
	if json.Unmarshal(msg.Params, &p) != nil {
		reply(nil, fmt.Errorf("host tool request is unqualified"))
		return h.reject("request_unqualified")
	}
	if h.session == nil || p.ThreadID != h.session.ProviderSessionID || p.TurnID != h.session.ProviderTurnID {
		reply(nil, fmt.Errorf("host tool coordinates mismatch"))
		return h.reject("coordinates_mismatch")
	}
	if p.Namespace != hostToolNamespace || p.CallID == "" || len(p.CallID) > 256 {
		reply(nil, fmt.Errorf("host tool authority missing"))
		return h.reject("tool_authority_missing")
	}
	return h.admit(a, p.CallID, p.Tool, p.Arguments, nil, reply, sink, seq, messageID, p.CallID)
}

func (h *hostDispatch) requestMCP(a *Adapter, request hostMCPCall, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) error {
	if request.reply == nil || request.callID == "" {
		return h.reject("mcp_request_unqualified")
	}
	if request.ctx != nil && request.ctx.Err() != nil {
		request.reply(nil, request.ctx.Err())
		h.log.Warn("codex: host MCP call cancelled before admission", "receipt", true, "call_id", request.callID, "cause_type", "mcp_request_cancelled_before_admission")
		return nil
	}
	priorIntent := h.mcpIntents.claimedIntentID(request.callID)
	matched, ready, err := h.mcpIntents.offer(request)
	if err != nil {
		request.reply(nil, err)
		h.log.Warn("codex: host MCP request could not join a current native intent", "receipt", true,
			"call_id", request.callID, "tool", request.tool, "cause_type", "native_intent_unavailable")
		return nil
	}
	if !ready {
		h.log.Info("codex: host MCP request is waiting for its native item intent", "receipt", true,
			"call_id", request.callID, "tool", request.tool, "pending", len(h.mcpIntents.pending))
		return nil
	}
	state := "joined_native_intent"
	if priorIntent != "" {
		state = "existing_wire_identity"
	}
	h.log.Info("codex: host MCP request matched native intent", "receipt", true,
		"call_id", request.callID, "item_id", h.mcpIntents.claimedIntentID(request.callID), "tool", request.tool, "state", state)
	for _, call := range matched {
		h.admitMCP(a, call, sink, seq, messageID)
	}
	return nil
}

func (h *hostDispatch) admitMCP(a *Adapter, request hostMCPCall, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) {
	reply := func(value *hostCallCompletion, err error) {
		if err != nil {
			request.reply(nil, err)
			return
		}
		result, encodeErr := mcpHostToolResult(h.ctx, h.log, request.callID, request.tool, value)
		request.reply(result, encodeErr)
	}
	if request.ctx != nil && request.ctx.Err() != nil {
		request.reply(nil, request.ctx.Err())
		return
	}
	_ = h.admit(a, request.callID, request.tool, request.arguments, request.ctx, reply, sink, seq, messageID, request.requestKey)
}

func (h *hostDispatch) reject(cause string) error {
	attrs := []any{"receipt", true, "cause_type", cause}
	if h.session != nil {
		attrs = append(attrs, "thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID)
	}
	h.log.Warn("codex: host tool request rejected", attrs...)
	return fmt.Errorf("codex: host tool request rejected: %s", cause)
}

func (h *hostDispatch) interruptTurn(a *Adapter) error {
	h.cancelPendingMCPIntents(fmt.Errorf("host operation cancelled"))
	h.log.Warn("codex: dispatch context cancelled, interrupting turn",
		"thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID)
	err := a.requestInterrupt(h.log, h.session)
	if err != nil {
		h.log.Warn("codex: turn/interrupt failed", "err", err)
	}
	return err
}

func (h *hostDispatch) admit(a *Adapter, callID, tool string, rawArgs json.RawMessage, requestCtx context.Context,
	reply func(*hostCallCompletion, error), sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, requestKey string) error {
	if callID == "" || len(callID) > 256 || !h.allowed[tool] || h.control == nil || h.control.Execute == nil {
		reply(nil, fmt.Errorf("host tool authority missing"))
		return h.reject("tool_authority_missing")
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(rawArgs, &args) != nil || args == nil {
		reply(nil, fmt.Errorf("host tool arguments must be an object"))
		return h.reject("arguments_not_object")
	}
	argsRaw, _ := json.Marshal(args)
	fingerprint, _ := json.Marshal(struct {
		Tool      string
		Arguments json.RawMessage
	}{tool, argsRaw})
	digest := sha256.Sum256(fingerprint)
	if old := h.calls[callID]; old != nil {
		if old.digest != digest {
			reply(nil, fmt.Errorf("host call identity payload changed"))
			return h.reject("call_identity_conflict")
		}
		if old.response != nil {
			reply(old.response, nil)
		} else {
			if len(old.replies) >= maxHostInFlight {
				reply(nil, fmt.Errorf("host call waiters full"))
				return h.reject("duplicate_waiters_full")
			}
			old.replies = append(old.replies, reply)
		}
		h.log.Info("codex: host tool request replayed", "receipt", true, "call_id", callID, "tool", tool, "completed", old.response != nil)
		return nil
	}
	if h.ctx.Err() != nil {
		reply(nil, h.ctx.Err())
		return h.reject("operation_cancelled")
	}
	if h.inFlight >= maxHostInFlight || len(h.calls) >= maxHostCalls {
		reply(nil, fmt.Errorf("host tool capacity unavailable"))
		return h.reject("host_tool_capacity")
	}
	call := seam.ToolCall{ID: seam.OpaqueID(callID), Name: tool, Arguments: rawArgs, Index: len(h.calls)}
	if err := a.emitToolStarted(sink, seq, messageID, call, &callID, nativeStartedDelta(call)); err != nil {
		reply(nil, err)
		return h.reject("stream_start_failed")
	}
	h.calls[callID] = &hostCallState{call: call, digest: digest, requestKey: requestKey, replies: []func(*hostCallCompletion, error){reply}}
	h.inFlight++
	attrs := []any{"receipt", true, "call_id", callID, "tool", tool, "in_flight", h.inFlight}
	if h.session != nil {
		attrs = append(attrs, "thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID)
	}
	if requestKey != "" {
		attrs = append(attrs, "transport_request_key", requestKey)
	}
	h.log.Info("codex: host tool queued", attrs...)
	go h.execute(call, requestCtx)
	return nil
}
