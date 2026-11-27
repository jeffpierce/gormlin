package codex

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostMCPRequestWaitsForExactCurrentNativeIntent(t *testing.T) {
	executions := 0
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "inspect"}},
		Execute: func(ctx context.Context, _ seam.ToolCall) (seam.ToolResult, error) {
			executions++
			return seam.ToolResult{Content: seam.TextContent("observed")}, nil
		},
	}
	session := &seam.ProviderSession{ProviderSessionID: "thread-current", ProviderTurnID: "turn-current"}
	host := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control}, session, hostTestLogger())
	defer host.close()
	a := &Adapter{log: hostTestLogger()}
	sink := &hostTestSink{}
	request := func(callID, args string) hostMCPCall {
		return hostMCPCall{callID: callID, requestKey: "request-" + callID, tool: "inspect", arguments: json.RawMessage(args),
			ctx: context.Background(), reply: func(result *hostMCPToolResult, err error) {}}
	}
	first := request("wire-1", `{"n":1,"nested":{"b":2,"a":1}}`)
	firstReply := make(chan hostMCPWaiter, 1)
	first.reply = func(result *hostMCPToolResult, err error) { firstReply <- hostMCPWaiter{result: result, err: err} }
	if err := host.requestMCP(a, first, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if host.inFlight != 0 || executions != 0 || len(sink.events) != 0 {
		t.Fatal("HTTP arrival executed or projected a host effect before native intent")
	}

	start := func(id, args string) []hostMCPCall {
		params, _ := json.Marshal(map[string]any{"threadId": session.ProviderSessionID, "turnId": session.ProviderTurnID,
			"item": map[string]any{"id": id, "type": itemTypeMCPToolCall, "server": hostMCPServerName,
				"tool": "inspect", "arguments": json.RawMessage(args)}})
		msg := InboundMessage{Method: notifyItemStarted, Params: params}
		if !belongsToTurn(msg, session) {
			t.Fatal("native intent fixture was not qualified to the active turn")
		}
		matched, owned := host.observeOwnMCP(msg)
		if !owned {
			t.Fatal("exact host MCP item was not intercepted")
		}
		return matched
	}
	if got := start("native-number-mismatch", `{"nested":{"a":1,"b":2},"n":1.0}`); len(got) != 0 {
		t.Fatal("numeric lexeme mismatch claimed the queued HTTP call")
	}
	if host.inFlight != 0 || executions != 0 {
		t.Fatal("a nonmatching native item executed the HTTP request")
	}
	matched := start("native-match", `{"nested":{"a":1,"b":2},"n":1}`)
	if len(matched) != 1 {
		t.Fatalf("matching native item released %d requests", len(matched))
	}
	host.dispatchMatchedMCP(a, matched, sink, new(int64), "message")
	if err := host.complete(a, <-host.done, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if reply := <-firstReply; reply.err != nil || reply.result == nil || executions != 1 {
		t.Fatalf("matched effect did not complete once: reply=%#v executions=%d", reply, executions)
	}

	// A same-wire retry reuses the existing call identity without consuming a
	// second native intent or executing another effect.
	replay := request("wire-1", `{"n":1,"nested":{"b":2,"a":1}}`)
	replayReply := make(chan hostMCPWaiter, 1)
	replay.reply = func(result *hostMCPToolResult, err error) { replayReply <- hostMCPWaiter{result: result, err: err} }
	if err := host.requestMCP(a, replay, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if got := <-replayReply; got.err != nil || got.result == nil || executions != 1 {
		t.Fatalf("same-wire replay was not retained: reply=%#v executions=%d", got, executions)
	}
	otherCtx, cancelOther := context.WithCancel(context.Background())
	other := request("wire-2", `{"n":1,"nested":{"a":1,"b":2}}`)
	other.ctx = otherCtx
	otherReply := make(chan hostMCPWaiter, 1)
	other.reply = func(result *hostMCPToolResult, err error) { otherReply <- hostMCPWaiter{result: result, err: err} }
	if err := host.requestMCP(a, other, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if host.inFlight != 0 || executions != 1 {
		t.Fatal("a second wire identity reused an already-claimed native intent")
	}
	changed := request("wire-2", `{"n":2}`)
	changedReply := make(chan hostMCPWaiter, 1)
	changed.reply = func(result *hostMCPToolResult, err error) { changedReply <- hostMCPWaiter{result: result, err: err} }
	if err := host.requestMCP(a, changed, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if got := <-changedReply; got.err == nil {
		t.Fatal("changed payload with a pending wire identity was not refused")
	}
	cancelOther()
	if host.pendingMCPIntentCount() != 0 {
		t.Fatal("cancelled pending request continued consuming intent capacity")
	}
	if got := <-otherReply; got.err == nil {
		t.Fatal("cancelled pending request was not settled")
	}
	host.close()
}

func TestHostMCPRequestContextCancelsOnlyItsExecution(t *testing.T) {
	entered := make(chan struct{})
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "inspect"}},
		Execute: func(ctx context.Context, _ seam.ToolCall) (seam.ToolResult, error) {
			close(entered)
			<-ctx.Done()
			return seam.ToolResult{}, ctx.Err()
		},
	}
	host := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control},
		&seam.ProviderSession{ProviderSessionID: "thread-current", ProviderTurnID: "turn-current"}, hostTestLogger())
	defer host.close()
	a := &Adapter{log: hostTestLogger()}
	sink := &hostTestSink{}
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	defer cancelRequest()
	result := make(chan hostMCPWaiter, 1)
	call := hostMCPCall{callID: "wire-cancel", requestKey: "key-cancel", tool: "inspect",
		arguments: json.RawMessage(`{}`), ctx: requestCtx,
		reply: func(value *hostMCPToolResult, err error) { result <- hostMCPWaiter{result: value, err: err} }}
	if _, ready, err := host.mcpIntents.start("native-cancel", "inspect", json.RawMessage(`{}`), ""); err != nil || ready {
		t.Fatalf("native intent setup: ready=%v err=%v", ready, err)
	}
	if err := host.requestMCP(a, call, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	<-entered
	cancelRequest()
	done := <-host.done
	if done.cause != "mcp_request_cancelled" || done.err == nil {
		t.Fatalf("request cancellation cause = %q, err=%v", done.cause, done.err)
	}
	if err := host.complete(a, done, sink, new(int64), "message"); err != nil {
		t.Fatal(err)
	}
	if reply := <-result; reply.err != nil || reply.result == nil || !reply.result.IsError {
		t.Fatalf("cancelled request was not settled with an explicit error result: %#v", reply)
	}
	if host.ctx.Err() != nil {
		t.Fatal("request cancellation incorrectly cancelled the accepted operation")
	}
}
