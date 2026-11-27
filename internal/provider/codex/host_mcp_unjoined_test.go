package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReleasedHostMCPStartAnswersHTTPBeforeSuccessorCompletes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var executions atomic.Int32
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "jobs", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) {
			executions.Add(1)
			return seam.ToolResult{}, nil
		},
	}
	session := &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "next"}
	req := seam.DispatchRequest{HostTools: control}
	log := hostTestLogger()
	host := newHostDispatch(ctx, req, session, log)
	server := &hostMCPServer{path: "/mcp", thread: session.ProviderSessionID, requests: make(map[[32]byte]*hostMCPReceipt)}
	if err := server.bind(session.ProviderSessionID, control, host, log); err != nil {
		t.Fatal(err)
	}
	sink := &hostTestSink{}
	notifs := make(chan InboundMessage)
	terminal := make(chan seam.DispatchOutcome, 1)
	errs := make(chan error, 1)
	go func() {
		defer host.close()
		out, err := (&Adapter{log: log}).awaitTurn(ctx, log, sink, req, session, notifs, host)
		terminal <- out
		errs <- err
	}()
	send := func(msg InboundMessage) {
		t.Helper()
		select {
		case notifs <- msg:
		case <-ctx.Done():
			t.Fatal("dispatch stopped receiving notifications")
		}
	}
	send(InboundMessage{Method: notifyItemStarted, Decision: managedbroker.ReleasedHostMCPIntent, Params: json.RawMessage(
		`{"threadId":"thread","turnId":"previous","item":{"type":"mcpToolCall","id":"exec-jobs","server":"gormlin_host","tool":"jobs","arguments":{"action":"spawn_status"}}}`)})
	for range 2 {
		body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"jobs","arguments":{"action":"spawn_status"}}}`
		request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader(body))
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		var response struct {
			Result hostMCPToolResult
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || !response.Result.IsError ||
			string(response.Result.StructuredContent) != `{"cause_type":"released_turn_host_mcp_intent"}` {
			t.Fatalf("expected an immediate, typed tool error: %s (%v)", recorder.Body, err)
		}
	}
	send(InboundMessage{Method: notifyTurnCompleted, Params: json.RawMessage(`{"threadId":"thread","turn":{"id":"next","status":"completed"}}`)})
	if out, err := <-terminal, <-errs; err != nil || out.TerminalEventType != seam.StreamMessageCompleted || executions.Load() != 0 {
		t.Fatalf("successor did not complete without executing the old request: %+v, err=%v, executions=%d", out, err, executions.Load())
	}
	for _, event := range sink.events {
		if event.EventType == seam.StreamToolStarted {
			t.Fatal("released tool request was projected as executed")
		}
	}
}

func TestReleasedHostMCPStartAnswersAlreadyWaitingRequest(t *testing.T) {
	log := hostTestLogger()
	session := &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "next"}
	host := newHostDispatch(context.Background(), seam.DispatchRequest{}, session, log)
	defer host.close()
	a, sink, seq := &Adapter{log: log}, &hostTestSink{}, new(int64)
	var reply *hostMCPToolResult
	call := hostMCPCall{callID: "early-http", tool: "jobs", arguments: json.RawMessage(`{"action":"spawn_status"}`),
		reply: func(value *hostMCPToolResult, _ error) { reply = value }}
	if err := host.requestMCP(a, call, sink, seq, "message"); err != nil || reply != nil {
		t.Fatalf("HTTP request was expected to wait: err=%v result=%+v", err, reply)
	}
	matched, owned := host.observeOwnMCP(InboundMessage{Method: notifyItemStarted, Decision: managedbroker.ReleasedHostMCPIntent,
		Params: json.RawMessage(`{"threadId":"thread","turnId":"previous","item":{"type":"mcpToolCall","id":"exec-jobs","server":"gormlin_host","tool":"jobs","arguments":{"action":"spawn_status"}}}`)})
	if !owned || len(matched) != 1 {
		t.Fatalf("released intent did not match the waiting request: owned=%v matches=%d", owned, len(matched))
	}
	host.dispatchMatchedMCP(a, matched, sink, seq, "message")
	if reply == nil || !reply.IsError || string(reply.StructuredContent) != `{"cause_type":"released_turn_host_mcp_intent"}` ||
		len(sink.events) != 0 || len(host.calls) != 0 || host.pendingMCPIntentCount() != 0 {
		t.Fatalf("waiting request was not refused without admission: %+v", reply)
	}
}

func TestNativeCompletedSettlesUnadmittedMCPAndStillRejectsInFlightTool(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		name := "unadmitted_only"
		if inFlight {
			name = "with_running_tool"
		}
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			a := &Adapter{log: log}
			session := &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "next"}
			control := &seam.HostToolControl{
				Definitions: []seam.ToolDefinition{{Name: "jobs"}},
				Execute: func(ctx context.Context, _ seam.ToolCall) (seam.ToolResult, error) {
					<-ctx.Done()
					return seam.ToolResult{}, ctx.Err()
				},
			}
			host := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control}, session, log)
			defer host.close()
			sink, seq := &hostTestSink{}, new(int64)
			if inFlight {
				if err := host.admit(a, "running", "jobs", json.RawMessage(`{}`), nil, func(*hostCallCompletion, error) {}, sink, seq, "message", ""); err != nil {
					t.Fatal(err)
				}
			}
			var reply *hostMCPToolResult
			call := hostMCPCall{callID: "orphan", tool: "jobs", arguments: json.RawMessage(`{}`),
				receivedAt: time.Now().Add(-time.Second),
				reply:      func(value *hostMCPToolResult, _ error) { reply = value }}
			if err := host.requestMCP(a, call, sink, seq, "message"); err != nil || reply != nil {
				t.Fatalf("unmatched request should wait for the terminal decision: err=%v reply=%+v", err, reply)
			}
			out, err := a.finishNativeTurn(log, session, sink, seq, "message", "completed", nil, host, newAssistantReportTracker(), nil, nil)
			if reply == nil || !reply.IsError || string(reply.StructuredContent) != `{"cause_type":"host_mcp_intent_unjoined"}` {
				t.Fatalf("missing typed orphan reply: %+v", reply)
			}
			var sawWarning bool
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var entry map[string]any
				if json.Unmarshal([]byte(line), &entry) == nil && entry["msg"] == "codex: unadmitted host MCP request answered" {
					waitMS, _ := entry["wait_ms"].(float64)
					sawWarning = entry["level"] == "WARN" && entry["call_id"] == "orphan" && entry["tool"] == "jobs" &&
						entry["cause_type"] == hostMCPIntentUnjoined && waitMS >= 1000
				}
			}
			if !sawWarning {
				t.Fatalf("missing orphan WARN with cause and wait: %s", &logs)
			}
			if inFlight {
				if err == nil || !strings.Contains(err.Error(), "host_tools_pending_at_terminal") || out.TerminalEventType != seam.StreamMessageFailed {
					t.Fatalf("terminal accepted an active tool: %+v, err=%v", out, err)
				}
			} else if err != nil || out.TerminalEventType != seam.StreamMessageCompleted {
				t.Fatalf("orphan converted completion to failure: %+v, err=%v", out, err)
			}
		})
	}
}

func TestUnjoinedMCPFailureHasOperatorExplanation(t *testing.T) {
	a := &Adapter{log: hostTestLogger()}
	sink := &hostTestSink{}
	out, _ := a.protocolFailure(&seam.ProviderSession{}, sink, new(int64), "message",
		hostMCPIntentUnjoined, errors.New("native MCP item absent"))
	if out.Failure == nil || out.Failure.Code != seam.CodeProtocolUnqualified || out.Failure.Message != hostMCPIntentUnjoinedMessage ||
		out.Failure.UnderlyingCause.Type != hostMCPIntentUnjoined || len(sink.events) != 1 ||
		sink.events[0].UnderlyingCause == nil || sink.events[0].UnderlyingCause.Type != hostMCPIntentUnjoined {
		t.Fatalf("missing typed unjoined failure: %+v, events=%+v", out.Failure, sink.events)
	}
}
