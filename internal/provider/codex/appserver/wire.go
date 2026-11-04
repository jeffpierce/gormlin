package appserver

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"sync/atomic"
)

// Ported from gormlin-app/internal/provider/codex/appserver/wire.go:76-243.
// Codex app-server uses JSONL objects without a jsonrpc version field. Inbound
// frames are classified by envelope shape: id+result/error is a reply,
// id+method is a server request, and method without id is a notification.
// The connection dispatch and child helpers below are the portable portions of
// old conn.go:365-434 and procutil/childproc helpers named in conn.go.

// Client-to-server request methods.
const (
	MethodInitialize           = "initialize"
	MethodThreadStart          = "thread/start"
	MethodThreadResume         = "thread/resume"
	MethodThreadRead           = "thread/read"
	MethodThreadSettingsUpdate = "thread/settings/update"
	MethodTurnStart            = "turn/start"
	MethodTurnSteer            = "turn/steer"
	MethodTurnInterrupt        = "turn/interrupt"

	MethodThreadCompactStart = "thread/compact/start"
	MethodThreadUnsubscribe  = "thread/unsubscribe"

	// MethodModelList lists the models this executable will accept, so nobody
	// types a model id (model_list.go).
	MethodModelList = "model/list"
)

// Client-to-server notification methods.
const MethodInitialized = "initialized"

// Server-to-client notification methods.
const (
	NotifThreadStarted     = "thread/started"
	NotifThreadClosed      = "thread/closed"
	NotifThreadStatus      = "thread/status/changed"
	NotifTurnStarted       = "turn/started"
	NotifTurnCompleted     = "turn/completed"
	NotifItemStarted       = "item/started"
	NotifItemCompleted     = "item/completed"
	NotifMCPToolProgress   = "item/mcpToolCall/progress"
	NotifAgentMsgDelta     = "item/agentMessage/delta"
	NotifReasoningDelta    = "item/reasoning/textDelta"
	NotifReasoningSummry   = "item/reasoning/summaryTextDelta"
	NotifThreadCompacted   = "thread/compacted"
	NotifAccountUpdated    = "account/updated"
	NotifAccountRateLimits = "account/rateLimits/updated"
	NotifTokenUsage        = "thread/tokenUsage/updated"
	NotifError             = "error"
)

// Server-to-client request methods. Every request must receive an answer.
const (
	ReqExecCommandApproval  = "execCommandApproval"
	ReqApplyPatchApproval   = "applyPatchApproval"
	ReqCommandExecApproval  = "item/commandExecution/requestApproval"
	ReqFileChangeApproval   = "item/fileChange/requestApproval"
	ReqPermissionsApproval  = "item/permissions/requestApproval"
	ReqToolCall             = "item/tool/call"
	ReqToolRequestUserInput = "item/tool/requestUserInput"
	ReqMCPElicitation       = "mcpServer/elicitation/request"
	ReqAttestationGenerate  = "attestation/generate"
	ReqChatgptTokensRefresh = "account/chatgptAuthTokens/refresh"
)

// IsDeferredServerRequest reports whether the adapter, not the transport,
// decides the answer: operator input, native approvals and MCP elicitation all
// depend on the conversation's permission tier or on the operator.
func IsDeferredServerRequest(method string) bool {
	switch method {
	case ReqToolRequestUserInput, ReqMCPElicitation, ReqCommandExecApproval, ReqFileChangeApproval,
		ReqExecCommandApproval, ReqApplyPatchApproval, ReqPermissionsApproval:
		return true
	default:
		return false
	}
}

type request struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type notification struct {
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

// response and errorResponse echo a server request's raw id. Request ids are
// a number-or-string union in the protocol, so decoding and re-encoding it as
// an integer could answer a different request.
type response struct {
	ID     json.RawMessage `json:"id"`
	Result any             `json:"result"`
}

type errorResponse struct {
	ID    json.RawMessage `json:"id"`
	Error rpcError        `json:"error"`
}

type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Params json.RawMessage `json:"params"`
	Error  *rpcError       `json:"error"`
}

func (e envelope) isRequest() bool      { return len(e.ID) > 0 && e.Method != "" }
func (e envelope) isNotification() bool { return len(e.ID) == 0 && e.Method != "" }
func (e envelope) isReply() bool        { return len(e.ID) > 0 && e.Method == "" }

type rpcError struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e rpcError) Error() string {
	return fmt.Sprintf("codex app-server: %s (code %d)", e.Message, e.Code)
}

const (
	codeMethodNotFound = -32601
	codeInternalError  = -32603
)

func (c *Conn) deliver(env envelope) {
	var id int64
	if err := json.Unmarshal(env.ID, &id); err != nil {
		slog.Warn("codex app-server: reply id unavailable", "module", "provider.codex", "cause_type", "invalid_reply_id", "id_bytes", len(env.ID), "effect", "reply dropped")
		return
	}
	c.pmu.Lock()
	ch, ok := c.pending[id]
	c.pmu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- env:
	default:
	}
}

func (c *Conn) answer(env envelope) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("codex app-server: request handler panicked", "module", "provider.codex", "cause_type", "handler_panic", "effect", "request answered with an internal error")
			_ = c.write(errorResponse{ID: env.ID, Error: rpcError{Code: codeInternalError, Message: "request handler failed"}})
		}
	}()
	if env.Method == ReqChatgptTokensRefresh {
		if gate := c.authGate.Load(); gate != nil {
			result, err := gate.answerTokenRefresh(env.Params)
			if err != nil {
				_ = c.write(errorResponse{ID: env.ID, Error: rpcError{Code: codeInternalError, Message: "captured token refresh unavailable"}})
				return
			}
			_ = c.write(response{ID: env.ID, Result: result})
			return
		}
	}
	if env.Method == ReqToolCall {
		c.answerToolCall(env)
		return
	}
	if IsDeferredServerRequest(env.Method) && c.opts.OnDeferredServerRequest != nil {
		var replied atomic.Bool
		reply := func(result any, err error) {
			if !replied.CompareAndSwap(false, true) {
				return
			}
			if err != nil {
				_ = c.write(errorResponse{ID: env.ID, Error: rpcError{Code: codeInternalError, Message: "operator input was not supplied"}})
				return
			}
			if result == nil {
				result = struct{}{}
			}
			_ = c.write(response{ID: env.ID, Result: result})
		}
		if c.opts.OnDeferredServerRequest(env.Method, env.Params, reply) {
			return
		}
	}
	h := c.opts.OnServerRequest
	if h == nil {
		_ = c.write(errorResponse{ID: env.ID, Error: rpcError{Code: codeMethodNotFound, Message: "this client does not handle " + env.Method}})
		return
	}
	result, err := h(env.Method, env.Params)
	if err != nil {
		_ = c.write(errorResponse{ID: env.ID, Error: rpcError{Code: codeInternalError, Message: "request handler refused"}})
		return
	}
	if result == nil {
		result = struct{}{}
	}
	_ = c.write(response{ID: env.ID, Result: result})
}

func (c *Conn) setReadErr(err error) {
	if err == nil {
		return
	}
	c.errMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	c.errMu.Unlock()
}

func (c *Conn) getReadErr() error {
	c.errMu.RLock()
	defer c.errMu.RUnlock()
	return c.readErr
}
