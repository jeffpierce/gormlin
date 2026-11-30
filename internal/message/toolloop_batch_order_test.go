package message

// toolloop_batch_order_test.go — the two order rules that must survive a
// concurrent batch (bug gormlin_bugs:426): a turn-ending call still skips the
// calls after it, and the repeated-failure stopper still stops the loop -- but
// a call that actually ran reports its real result, never a "not run" mark.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	plantool "github.com/jeffpierce/gormlin/internal/tools/plan"
)

// quietLog keeps a test's receipts out of the test output without racing: the
// calls of one batch log from their own goroutines.
func quietLog() *slog.Logger { return slog.New(slog.NewJSONHandler(io.Discard, nil)) }

// TestToolBatchWithPlanCallKeepsSerialOrder pins the rule the parallel path
// must not move: a call that ends the turn still marks the calls after it "not
// run", because they never started.
func TestToolBatchWithPlanCallKeepsSerialOrder(t *testing.T) {
	_, wrapped := newTestSink()
	logs := &syncLogBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	registry := tools.NewRegistry()
	afterPlanRan := false
	registry.RegisterRich(tools.ToolDefinition{Name: plantool.PlanToolName}, func(_ context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		result := tools.TextResult("plan shown to the operator for approval")
		result.ToolCallID = call.ID
		result.EndTurn = true
		return result, nil
	})
	registry.Register(tools.ToolDefinition{Name: "after_plan"}, func(context.Context, tools.ToolCall) (string, error) {
		afterPlanRan = true
		return "ran after the plan", nil
	})

	outcome, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{
		Sink: wrapped, Registry: registry, Log: log,
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			t.Error("redispatch after a turn-ending call")
			return ToolLoopOutcome{}, nil
		},
	}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{
		{ID: "call-plan", Name: plantool.PlanToolName},
		{ID: "call-after", Name: "after_plan"},
	}})
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v", err)
	}
	if afterPlanRan {
		t.Fatal("the call after the plan ran: a turn-ending batch must keep the serial order")
	}
	if !outcome.LoopStopped || outcome.StopReason != StopReasonEndTurn {
		t.Fatalf("outcome = %+v, want the named end-turn loop stop", outcome)
	}
	if len(parts) != 4 {
		t.Fatalf("parts = %v, want 4 (the plan's pair plus the not-run pair)", parts)
	}
	if got := textOf(parts[3]); got != "Not run because an earlier tool call in this turn ended the turn." {
		t.Fatalf("not-run text = %q", got)
	}
	if parts[3].ToolResult == nil || !parts[3].ToolResult.IsError {
		t.Fatalf("not-run result = %+v, want an error result so the model sees it", parts[3].ToolResult)
	}
	printed := logs.String()
	for _, want := range []string{`"message: tool batch scheduled"`, `"decision":"serial"`, `"cause":"batch_carries_turn_ending_call"`} {
		if !strings.Contains(printed, want) {
			t.Fatalf("batch receipt missing %s:\n%s", want, printed)
		}
	}
}

// TestToolBatchRepeatedFailureStopsAfterBatchWithoutNotRunMarks pins the other
// rule: when the stopper trips inside a parallel batch, every call in it
// already ran and must report its real result -- never "not run".
func TestToolBatchRepeatedFailureStopsAfterBatchWithoutNotRunMarks(t *testing.T) {
	_, wrapped := newTestSink()
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "broken_batch"}, func(context.Context, tools.ToolCall) (string, error) {
		return "", errors.New("same failure")
	})
	outcome, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{
		Sink: wrapped, Registry: registry, Log: quietLog(),
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			t.Error("redispatch after the stopper tripped")
			return ToolLoopOutcome{}, nil
		},
	}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{
		{ID: "call-1", Name: "broken_batch", Arguments: json.RawMessage(`{"n":1}`)},
		{ID: "call-2", Name: "broken_batch", Arguments: json.RawMessage(`{"n":1}`)},
		{ID: "call-3", Name: "broken_batch", Arguments: json.RawMessage(`{"n":1}`)},
	}})
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v", err)
	}
	if !outcome.LoopStopped || outcome.StopReason != StopReasonEndTurn {
		t.Fatalf("outcome = %+v, want the loop stopped after the batch", outcome)
	}
	if len(parts) != 7 {
		t.Fatalf("parts = %d, want 7 (3 pairs plus the stop notice)", len(parts))
	}
	for i := 0; i < 3; i++ {
		if got := textOf(parts[2*i+1]); got != "same failure" {
			t.Fatalf("parts[%d] = %q, want the call's real (failed) result", 2*i+1, got)
		}
	}
	if notice := textOf(parts[6]); !strings.Contains(notice, "stopped to avoid a loop") {
		t.Fatalf("last part = %q, want the repeated-failure notice", notice)
	}
	for _, part := range parts {
		if strings.Contains(textOf(part), "Not run because") {
			t.Fatalf("a call that ran was labelled not run: %q", textOf(part))
		}
	}
}

// TestToolBatchPanicIsThatCallsErrorResult: one call's panic must not take the
// batch or its siblings down.
func TestToolBatchPanicIsThatCallsErrorResult(t *testing.T) {
	_, wrapped := newTestSink()
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "panics_batch"}, func(context.Context, tools.ToolCall) (string, error) {
		panic("handler exploded")
	})
	registry.Register(tools.ToolDefinition{Name: "fine_batch"}, func(context.Context, tools.ToolCall) (string, error) {
		return "fine result", nil
	})
	_, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{
		Sink: wrapped, Registry: registry, Log: quietLog(),
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		},
	}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{
		{ID: "call-panics", Name: "panics_batch"},
		{ID: "call-fine", Name: "fine_batch"},
	}})
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v, want the panic turned into that call's result", err)
	}
	if len(parts) != 4 {
		t.Fatalf("parts = %v, want 4", parts)
	}
	if parts[1].ToolResult == nil || !parts[1].ToolResult.IsError || !strings.Contains(textOf(parts[1]), "panicked") {
		t.Fatalf("panicking call's result = %+v, want an error result naming the panic", parts[1].ToolResult)
	}
	if got := textOf(parts[3]); got != "fine result" {
		t.Fatalf("sibling result = %q, want the sibling to keep its own result", got)
	}
}
