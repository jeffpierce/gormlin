package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOperationMCPReturnsCanonicalHostImagesAndReplaysIdentity(t *testing.T) {
	pixels := []byte("verified host pixels")
	canonicalImage := testImageBlock(pixels)
	canonicalImage.Data = nil
	transientImage := testImageBlock(pixels)
	var executions atomic.Int32
	sink := &hostTestSink{}
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "capture", Description: "Capture", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)}},
		Execute: func(_ context.Context, call seam.ToolCall) (seam.ToolResult, error) {
			executions.Add(1)
			return seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "before"}, canonicalImage, {Type: seam.ContentBlockText, Text: "after"}}}}, nil
		},
		HydrateImages: func(_ context.Context, result seam.ToolResult) (seam.ToolResult, error) {
			if len(sink.events) == 0 || sink.events[len(sink.events)-1].EventType != seam.StreamToolCompleted {
				t.Fatal("provider hydration preceded canonical completion")
			}
			result.Content.Blocks = append([]seam.ContentBlock(nil), result.Content.Blocks...)
			result.Content.Blocks[1].Data = transientImage.Data
			return result, nil
		},
	}
	host := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control},
		&seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}, hostTestLogger())
	defer host.close()
	server, err := startHostMCPServer(control, host, hostTestLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	a := &Adapter{log: hostTestLogger()}
	call := func(arguments string) hostMCPResponse {
		t.Helper()
		if len(host.calls) == 0 {
			params, _ := json.Marshal(map[string]any{"item": map[string]any{"id": "native-capture-1", "type": itemTypeMCPToolCall,
				"server": hostMCPServerName, "tool": "capture", "arguments": json.RawMessage(arguments)}})
			if _, owned := host.observeOwnMCP(InboundMessage{Method: notifyItemStarted, Params: params}); !owned {
				t.Fatal("host MCP native intent was not observed")
			}
		}
		body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"capture","arguments":` + arguments + `}}`
		done := make(chan hostMCPResponse, 1)
		go func() {
			response, err := http.Post(server.url, "application/json", strings.NewReader(body))
			if err != nil {
				done <- hostMCPResponse{Error: &hostMCPError{Code: -1, Message: err.Error()}}
				return
			}
			defer response.Body.Close()
			var value hostMCPResponse
			_ = json.NewDecoder(response.Body).Decode(&value)
			done <- value
		}()
		request := <-host.mcpCalls
		if err := host.requestMCP(a, request, sink, new(int64), "message"); err != nil {
			t.Fatal(err)
		}
		if host.inFlight > 0 {
			if err := host.complete(a, <-host.done, sink, new(int64), "message"); err != nil {
				t.Fatal(err)
			}
		}
		return <-done
	}

	for _, message := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	} {
		response, err := http.Post(server.url, "application/json", strings.NewReader(message))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("MCP handshake/list HTTP status=%d", response.StatusCode)
		}
	}
	first := call(`{"x":1}`)
	if first.Error != nil || executions.Load() != 1 {
		t.Fatalf("first MCP call error=%#v executions=%d", first.Error, executions.Load())
	}
	resultBytes, _ := json.Marshal(first.Result)
	var result hostMCPToolResult
	if err := json.Unmarshal(resultBytes, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 3 || result.Content[0].Type != "text" || *result.Content[0].Text != "before" ||
		result.Content[1].Type != "image" || *result.Content[1].MimeType != "image/png" || result.Content[2].Type != "text" || *result.Content[2].Text != "after" {
		t.Fatalf("ordered MCP content = %#v", result.Content)
	}
	if data, err := base64.StdEncoding.DecodeString(*result.Content[1].Data); err != nil || string(data) != string(pixels) {
		t.Fatalf("image data = %q, %v", data, err)
	}
	meta, ok := result.Meta["gormlin"].(map[string]any)
	if !ok || meta["host_call_id"] == "" || meta["request_key"] == "" {
		t.Fatalf("correlation metadata = %#v", result.Meta)
	}
	second := call(`{"x":1}`)
	if second.Error != nil || executions.Load() != 1 {
		t.Fatalf("same MCP request identity replayed effect: err=%#v executions=%d", second.Error, executions.Load())
	}
	changed := call(`{"x":2}`)
	changedBytes, _ := json.Marshal(changed.Result)
	var changedResult hostMCPToolResult
	_ = json.Unmarshal(changedBytes, &changedResult)
	if changed.Error != nil || !changedResult.IsError || executions.Load() != 1 {
		t.Fatalf("changed-payload replayed effect: error=%#v executions=%d", changed.Error, executions.Load())
	}
	if len(sink.events) != 2 || sink.events[0].EventType != seam.StreamToolStarted || sink.events[1].EventType != seam.StreamToolCompleted {
		t.Fatalf("canonical host events duplicated or missing: %#v", sink.events)
	}
	retained := sink.events[1].ToolEvent.Result.Content.Blocks[1]
	if retained.URI != canonicalImage.URI || len(retained.Data) != 0 {
		t.Fatal("provider MCP image bytes replaced the canonical object reference")
	}
}
