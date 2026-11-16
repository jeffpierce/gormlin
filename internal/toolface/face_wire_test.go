package toolface

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The wire shapes a client decodes, declared for the tests only: the face's
// encoding belongs to the MCP SDK, and these read what it wrote.

const codeInvalidParams = jsonrpc.CodeInvalidParams

// ErrorObject is the JSON-RPC error member.
type ErrorObject struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// rpcResponse is one JSON-RPC response as it arrived.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *ErrorObject    `json:"error"`
}

// ToolsListResult is the tools/list result.
type ToolsListResult struct {
	Tools []ToolDescriptor `json:"tools"`
}

// ToolDescriptor is one listed tool.
type ToolDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// InitializeResult is the initialize result.
type InitializeResult struct {
	ProtocolVersion string `json:"protocolVersion"`
	Capabilities    struct {
		Tools *struct {
			ListChanged bool `json:"listChanged"`
		} `json:"tools"`
	} `json:"capabilities"`
	ServerInfo struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
	Instructions string `json:"instructions"`
}

// handle POSTs one raw message through the face's whole HTTP handler (gate,
// body bound, SDK server, middleware, call pipeline) the way a legacy client
// does: no current-revision _meta and no protocol header. A 202 (a
// notification) returns nil.
func handle(t *testing.T, s *Server, raw string) *rpcResponse {
	t.Helper()
	if s.bound.Load() == nil {
		s.setBound("127.0.0.1:1")
	}
	bound := *s.bound.Load()
	req := httptest.NewRequest(http.MethodPost, "http://"+bound+"/", strings.NewReader(raw))
	req.Host = bound
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", defaultAccept)
	recorder := httptest.NewRecorder()
	s.HTTPHandler().ServeHTTP(recorder, req)
	if recorder.Code == http.StatusAccepted {
		return nil
	}
	var resp rpcResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("status %d, body is not a JSON-RPC response: %q", recorder.Code, recorder.Body.String())
	}
	return &resp
}

// decodeResult unmarshals a response's result into dst.
func decodeResult(t *testing.T, resp *rpcResponse, dst any) {
	t.Helper()
	if resp == nil {
		t.Fatal("expected a response, got nil")
	}
	if resp.Error != nil {
		t.Fatalf("expected result, got error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	if err := json.Unmarshal(resp.Result, dst); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
}

func callResult(t *testing.T, resp *rpcResponse) ToolsCallResult {
	t.Helper()
	var result ToolsCallResult
	decodeResult(t, resp, &result)
	return result
}
