package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A tool_search call in the real tool loop loads the tool, returns a
// tool_reference result, and records the decision on the call's one event
// without the query text.
func TestToolLoopAnswersToolSearch(t *testing.T) {
	defs := []seam.ToolDefinition{
		{Name: "fs", Description: "files", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "schedule", Description: "timers and reminders", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	set := toolload.New(defs)
	var output bytes.Buffer
	handler := diag.New(slog.NewJSONHandler(&output, nil))
	handler.SetLevel(slog.LevelInfo) // a completed call's event is INFO
	log := slog.New(handler)
	op := &opState{operationID: "op-ts", traceID: "trace-ts", commandID: "cmd-ts"}
	wrapped := newSequencedSink(&fakeSink{}, seam.ConfigRevisionInt(1), op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	_, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{OperationID: op.operationID, MessageID: "m", Sink: wrapped,
		Registry: tools.NewRegistry(), Log: log, UnitLog: log, Loader: set,
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		}}, ToolLoopOutcome{StopReason: StopReasonToolUse,
		ToolCalls: []tools.ToolCall{{ID: "c1", Name: "tool_search", Arguments: json.RawMessage(`{"query":"reminders private-words"}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	result := parts[1].ToolResult
	if result == nil || result.IsError || len(result.Content.Blocks) != 1 ||
		result.Content.Blocks[0].Type != seam.ContentBlockToolReference || result.Content.Blocks[0].Text != "schedule" {
		t.Fatalf("tool_search result is not a tool_reference to schedule: %+v", result)
	}
	if !set.IsLoaded("schedule") {
		t.Fatal("schedule not loaded")
	}
	logs := output.String()
	event := onlyCallEvent(t, &output)
	if fields, _ := event["fields"].(map[string]any); fields["tool_search_decision"] != "loaded" || fields["loaded_now"] != "schedule" {
		t.Fatalf("tool_search decision not on the call's event: %s", logs)
	}
	if strings.Contains(logs, "private-words") {
		t.Fatal("query text leaked into diagnostics")
	}
}
