package message

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestToolBatchMCPDisableThenEnable(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	listener := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer listener.Close()
	ctx := fullTierCtx()
	manager := mcpclient.NewManager(ctx, quietLog(), nil)
	defer manager.Close()
	shared := true
	cfg := seam.MCPServerConfig{Name: "test", Enabled: true, Transport: "streamable-http", URL: listener.URL, Shared: &shared}
	if err := manager.ApplyConfig(ctx, []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatal(err)
	}
	old, err := manager.Enable(ctx, "test")
	if err != nil || !old.RuntimeEnabled {
		t.Fatalf("initial enable: %+v, %v", old, err)
	}
	registry := tools.NewRegistry()
	handler := mcpgateway.Handler(mcpgateway.Deps{Gateway: manager})
	enabled := make(chan struct{})
	registry.RegisterRich(mcpgateway.Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		// Give a concurrent enable the first turn at the manager lock. An
		// ordered batch cannot start it yet, so release disable on the timer.
		if call.ID == "off" {
			select {
			case <-enabled:
			case <-time.After(200 * time.Millisecond):
			}
		} else {
			defer close(enabled)
		}
		return handler(ctx, call)
	})
	_, sink := newTestSink()
	_, parts, err := RunToolLoop(ctx, ToolLoopParams{Sink: sink, Registry: registry, Log: quietLog(), Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
		return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
	}}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{
		{ID: "off", Name: "mcp", Arguments: json.RawMessage(`{"action":"disable","server_name":"test"}`)},
		{ID: "on", Name: "mcp", Arguments: json.RawMessage(`{"action":"enable","server_name":"test"}`)},
	}})
	if err != nil || len(parts) != 4 {
		t.Fatalf("batch: %v, %v", parts, err)
	}
	var got seam.MCPServerState
	if err := json.Unmarshal([]byte(textOf(parts[3])), &got); err != nil {
		t.Fatalf("enable: %s: %v", textOf(parts[3]), err)
	}
	states, err := manager.Status(ctx)
	if err != nil || len(states) != 1 {
		t.Fatalf("status: %v, %v", states, err)
	}
	if !got.RuntimeEnabled || got.Generation <= old.Generation || !states[0].RuntimeEnabled || states[0].Generation != got.Generation {
		t.Fatalf("old generation %d; disable %s; enable %s; final state %s", old.Generation, textOf(parts[1]), textOf(parts[3]), states[0].State)
	}
}

func TestToolBatchMCPRestartMatchesOnlySameServer(t *testing.T) {
	calls := []tools.ToolCall{
		{Name: "mcp", Arguments: json.RawMessage(`{"action":"disable","server_name":"one"}`)},
		{Name: "exec"},
		{Name: "mcp", Arguments: json.RawMessage(`{"action":"enable","server_name":"two"}`)},
	}
	p := ToolLoopParams{}
	if mode, _ := p.scheduleBatch(context.Background(), calls, 1, quietLog()); mode != batchModeParallel {
		t.Fatal("independent servers should run concurrently")
	}
	calls[2].Arguments = json.RawMessage(`{"action":"enable","server_name":"one"}`)
	if mode, cause := p.scheduleBatch(context.Background(), calls, 1, quietLog()); mode != batchModeSerial || cause != "mcp_disable_before_enable" {
		t.Fatalf("restart: %s %s", mode, cause)
	}
}
