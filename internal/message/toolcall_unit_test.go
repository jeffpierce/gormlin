package message

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const testTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

// callEvents decodes every tool.call unit event in a JSON log.
func callEvents(t *testing.T, output *bytes.Buffer) []map[string]any {
	t.Helper()
	var events []map[string]any
	scanner := bufio.NewScanner(bytes.NewReader(output.Bytes()))
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var line map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("log line is not JSON: %s (%v)", scanner.Bytes(), err)
		}
		if line["msg"] == "unit.end" && line["unit_kind"] == UnitKindToolCall {
			events = append(events, line)
		}
	}
	return events
}

func onlyCallEvent(t *testing.T, output *bytes.Buffer) map[string]any {
	t.Helper()
	events := callEvents(t, output)
	if len(events) != 1 {
		t.Fatalf("tool.call events = %d, want 1: %s", len(events), output.Bytes())
	}
	return events[0]
}

func runOneCall(t *testing.T, ctx context.Context, registry *tools.Registry, call tools.ToolCall) (*bytes.Buffer, []seam.ContentBlock) {
	t.Helper()
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	op := &opState{operationID: "operation-unit", traceID: testTraceID, commandID: "command-unit"}
	sink := newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), op,
		seam.SendCommand{CommandID: op.commandID, MessageID: "message-unit"}, "stream-unit")
	_, parts, err := RunToolLoop(ctx, ToolLoopParams{OperationID: op.operationID, MessageID: "message-unit",
		Sink: sink, Registry: registry, Log: log, UnitLog: log, TraceID: testTraceID,
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		}}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{call}})
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	return &output, parts
}

// A handler panic is one failed event with a typed host cause: no separate
// panic line, no untyped-error text, and Run writes no tool.run event of its own.
func TestToolCallPanicIsOneFailedEvent(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "panics"}, func(context.Context, tools.ToolCall) (string, error) {
		var m map[string]int
		m["boom"]++
		return "", nil
	})
	output, parts := runOneCall(t, fullTierCtx(), registry, tools.ToolCall{ID: "call-panic", Name: "panics"})
	if parts[1].ToolResult == nil || !parts[1].ToolResult.IsError {
		t.Fatalf("panic did not become an error result: %+v", parts)
	}
	event := onlyCallEvent(t, output)
	cause, _ := event["cause"].(map[string]any)
	if event["level"] != "ERROR" || event["outcome"] != "failed" || event["effect_state"] != "unknown" ||
		cause["type"] != "handler_panic" || !strings.Contains(cause["detail"].(string), "nil map") {
		t.Fatalf("panic event = %v", event)
	}
	if chain, _ := cause["chain"].([]any); len(chain) == 0 || !strings.Contains(chain[0].(string), "toolcall_unit_test.go") {
		t.Errorf("panic chain does not start at the panicking frame: %v", cause["chain"])
	}
	logs := output.String()
	for _, absent := range []string{"untyped error", `"unit_kind":"tool.run"`, "tool handler panicked"} {
		if strings.Contains(logs, absent) {
			t.Errorf("log contains %q: %s", absent, logs)
		}
	}
}

// A call inside a parent unit inherits its trace and names it as parent.
func TestToolCallInheritsParentUnit(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "ok"}, func(context.Context, tools.ToolCall) (string, error) {
		return "fine", nil
	})
	ctx, parent := diag.StartUnit(fullTierCtx(), slog.New(slog.DiscardHandler),
		diag.UnitSpec{Kind: "message.send", Module: seam.ModuleMessage})
	output, _ := runOneCall(t, ctx, registry, tools.ToolCall{ID: "call-ok", Name: "ok"})
	event := onlyCallEvent(t, output)
	if event["trace_id"] != parent.TraceID() || event["parent_unit_id"] != parent.UnitID() {
		t.Fatalf("event trace=%v parent=%v, want %s %s", event["trace_id"], event["parent_unit_id"], parent.TraceID(), parent.UnitID())
	}
	if event["trace_id_conflict"] != testTraceID {
		t.Errorf("a supplied trace that loses to the parent's should be named: %v", event["trace_id_conflict"])
	}
}
