package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxHostMCPRequestBytes = 8 << 20

type hostMCPCall struct {
	callID     string
	requestKey string
	tool       string
	arguments  json.RawMessage
	ctx        context.Context
	reply      func(*hostMCPToolResult, error)
}
type hostMCPRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type hostMCPResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *hostMCPError   `json:"error,omitempty"`
}
type hostMCPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type hostMCPToolResult struct {
	Content           []hostMCPContent `json:"content"`
	IsError           bool             `json:"isError"`
	StructuredContent json.RawMessage  `json:"structuredContent,omitempty"`
	Meta              map[string]any   `json:"_meta,omitempty"`
}
type hostMCPContent struct {
	Type        string                   `json:"type"`
	Text        *string                  `json:"text,omitempty"`
	Data        *string                  `json:"data,omitempty"`
	MimeType    *string                  `json:"mimeType,omitempty"`
	URI         *string                  `json:"uri,omitempty"`
	Name        *string                  `json:"name,omitempty"`
	Title       *string                  `json:"title,omitempty"`
	Description *string                  `json:"description,omitempty"`
	Size        *int64                   `json:"size,omitempty"`
	Resource    *hostMCPEmbeddedResource `json:"resource,omitempty"`
}
type hostMCPEmbeddedResource struct {
	URI      string  `json:"uri"`
	MimeType string  `json:"mimeType,omitempty"`
	Text     *string `json:"text,omitempty"`
	Blob     *string `json:"blob,omitempty"`
}
type hostMCPCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Meta      struct {
		ThreadID string `json:"threadId"`
	} `json:"_meta"`
}

func (s *hostMCPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Path) != len(s.path) || subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(s.path)) != 1 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "MCP endpoint accepts POST requests only", http.StatusMethodNotAllowed)
		return
	}
	host, thread, epoch, definitions, log := s.binding()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHostMCPRequestBytes))
	if err != nil {
		http.Error(w, "MCP request body exceeds the transport bound", http.StatusRequestEntityTooLarge)
		return
	}
	var request hostMCPRequest
	if json.Unmarshal(body, &request) != nil || request.JSONRPC != "2.0" || request.Method == "" {
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: nullMCPID(request.ID), Error: &hostMCPError{Code: -32600, Message: "Invalid JSON-RPC request"}})
		return
	}
	if strings.HasPrefix(request.Method, "notifications/") || len(request.ID) == 0 || bytes.Equal(bytes.TrimSpace(request.ID), []byte("null")) {
		if request.Method == "notifications/cancelled" {
			s.cancelRequest(r.Header.Get("Mcp-Session-Id"), request.Params, epoch)
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch request.Method {
	case "initialize":
		var session [32]byte
		if _, err := rand.Read(session[:]); err != nil {
			http.Error(w, "MCP session identity unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Mcp-Session-Id", base64.RawURLEncoding.EncodeToString(session[:]))
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]string{"name": hostMCPServerName, "version": "1"},
		}})
	case "ping":
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: map[string]any{}})
	case "tools/list":
		log.Info("codex: thread MCP tools listed", "server", hostMCPServerName, "thread_id", thread,
			"served_count", len(definitions), "tool_names", hostMCPToolNames(definitions))
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: hostMCPToolsList(definitions)})
	case "tools/call":
		s.handleToolCall(w, r, request, host, thread, epoch)
	default:
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Error: &hostMCPError{Code: -32601, Message: "Method not supported"}})
	}
}

func hostMCPToolNames(definitions []seam.ToolDefinition) []string {
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition.Name)
	}
	return names
}

func hostMCPToolsList(definitions []seam.ToolDefinition) any {
	tools := make([]map[string]any, 0, len(definitions))
	for _, definition := range definitions {
		tools = append(tools, map[string]any{"name": definition.Name, "description": definition.Description,
			"inputSchema": json.RawMessage(definition.InputSchema)})
	}
	return map[string]any{"tools": tools}
}

func (s *hostMCPServer) handleToolCall(w http.ResponseWriter, r *http.Request, request hostMCPRequest, host *hostDispatch, thread string, epoch uint64) {
	var params hostMCPCallParams
	if json.Unmarshal(request.Params, &params) != nil || params.Name == "" {
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Error: &hostMCPError{Code: -32602, Message: "Invalid tools/call parameters"}})
		return
	}
	if host == nil || host.ctx.Err() != nil || (params.Meta.ThreadID != "" && params.Meta.ThreadID != thread) {
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("No active host operation owns this request on this native thread.")})
		return
	}
	if !s.claimRequest(r.Header.Get("Mcp-Session-Id"), request.ID, epoch) {
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("This MCP request belongs to a previous host operation; its retained outcome must be inspected before retrying.")})
		return
	}
	if len(params.Arguments) == 0 || string(params.Arguments) == "null" {
		params.Arguments = json.RawMessage(`{}`)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(params.Arguments, &object) != nil || object == nil {
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Error: &hostMCPError{Code: -32602, Message: "Tool arguments must be an object"}})
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host tool capacity is full.")})
		return
	}
	callID, requestKey := hostMCPIdentity(r.Header.Get("Mcp-Session-Id"), request.ID)
	callCtx, cancel := context.WithCancel(r.Context())
	unregister := s.registerCancel(r.Header.Get("Mcp-Session-Id"), request.ID, cancel)
	defer func() { unregister(); cancel() }()
	response := make(chan hostMCPWaiter, 1)
	call := hostMCPCall{callID: callID, requestKey: requestKey, tool: params.Name, arguments: params.Arguments, ctx: callCtx,
		reply: func(result *hostMCPToolResult, err error) { response <- hostMCPWaiter{result: result, err: err} }}
	select {
	case host.mcpCalls <- call:
	case <-callCtx.Done():
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host tool request was cancelled.")})
		return
	case <-host.ctx.Done():
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host operation was cancelled.")})
		return
	}
	select {
	case reply := <-response:
		if reply.err != nil || reply.result == nil {
			writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host tool result is unavailable.")})
			return
		}
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: reply.result})
	case <-callCtx.Done():
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host tool request was cancelled.")})
	case <-host.ctx.Done():
		writeHostMCP(w, hostMCPResponse{JSONRPC: "2.0", ID: request.ID, Result: failedHostMCPResult("Host operation was cancelled.")})
	}
}

type hostMCPWaiter struct {
	result *hostMCPToolResult
	err    error
}

func hostMCPIdentity(session string, id json.RawMessage) (string, string) {
	hash := sha256.Sum256(append(append([]byte(session), 0), id...))
	requestKey := base64.RawURLEncoding.EncodeToString(hash[:12])
	return "mcp-" + base64.RawURLEncoding.EncodeToString(hash[:]), requestKey
}

func writeHostMCP(w http.ResponseWriter, response hostMCPResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func nullMCPID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func failedHostMCPResult(text string) *hostMCPToolResult {
	return &hostMCPToolResult{IsError: true, Content: []hostMCPContent{{Type: "text", Text: &text}}}
}
