// ported from gormlin-app internal/mcp/server/rpc.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the quarry reused its parent internal/mcp package for
// JSONRPCVersion and ErrorObject; W has no MCP wire package, so the two wire
// values this envelope needs are declared here, where the envelope that uses
// them lives. Ids stay json.RawMessage so they round-trip verbatim.
// divergences: none.
package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// JSONRPCVersion is the only version this face speaks or accepts.
const JSONRPCVersion = "2.0"

// JSON-RPC 2.0 error codes used by the dispatcher.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// ErrorObject is the JSON-RPC error member.
type ErrorObject struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// rpcRequest is an incoming JSON-RPC message. A missing (or explicit null) id
// marks a notification: no response is produced.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcResponse is an outgoing JSON-RPC response. Exactly one of Result or Error
// is set. ID echoes the request id byte-for-byte, because a server must return
// whatever id the caller chose and JSON-RPC permits strings.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *ErrorObject    `json:"error,omitempty"`
}

// isNotification reports whether the request carries no usable id.
func (r *rpcRequest) isNotification() bool {
	return len(r.ID) == 0 || bytes.Equal(bytes.TrimSpace(r.ID), []byte("null"))
}

func resultResponse(id json.RawMessage, result any) *rpcResponse {
	return &rpcResponse{JSONRPC: JSONRPCVersion, ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string) *rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &rpcResponse{
		JSONRPC: JSONRPCVersion,
		ID:      id,
		Error:   &ErrorObject{Code: code, Message: message},
	}
}

// HandleMessage processes one JSON-RPC message and returns the response to
// send, or nil when the message is a notification (notifications get no
// response body — the HTTP layer answers 202 Accepted).
//
// The method set is exactly initialize, ping, tools/list and tools/call: this
// face never pushes, has no sessions, and serves no resources or prompts.
func (s *Server) HandleMessage(ctx context.Context, body []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return errorResponse(nil, codeParseError, "could not parse the JSON-RPC message: "+err.Error())
	}
	if req.JSONRPC != JSONRPCVersion || req.Method == "" {
		if req.isNotification() {
			return nil
		}
		return errorResponse(req.ID, codeInvalidRequest, "not a valid JSON-RPC 2.0 request: jsonrpc must be \"2.0\" and method must be set")
	}

	// Notifications: acknowledged by transport, never answered. Every
	// notification a client sends (initialized, cancelled, …) is a no-op for
	// this stateless face.
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}
	if req.isNotification() {
		// A request-shaped method with no id still cannot be answered.
		return nil
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.ID, req.Params)
	case "ping":
		return resultResponse(req.ID, map[string]any{})
	case "tools/list":
		return s.handleToolsList(ctx, req.ID)
	case "tools/call":
		return s.handleToolsCall(ctx, req.ID, req.Params)
	default:
		return errorResponse(req.ID, codeMethodNotFound, "method not supported by this server: "+req.Method)
	}
}
