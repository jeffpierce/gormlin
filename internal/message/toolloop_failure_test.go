package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestToolLoopStopsAfterThreeIdenticalFailures(t *testing.T) {
	var logs bytes.Buffer
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "broken_tool"}, func(context.Context, tools.ToolCall) (string, error) {
		return "private_failure_body", errors.New("same failure: upstream said Bearer private_bearer_token_value")
	})
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	op := &opState{operationID: "loop-operation", traceID: "loop-trace"}
	down := &fakeSink{}
	sink := newSequencedSink(down, seam.ConfigRevisionInt(1), op, seam.SendCommand{MessageID: "loop-message"}, "loop-stream")
	redispatches := 0
	call := func(id string) tools.ToolCall {
		return tools.ToolCall{ID: id, Name: "broken_tool", Arguments: json.RawMessage(`{"private":"private_argument_value","n":1}`)}
	}
	// Full tier, so the handler runs. (Under a bare context every call was
	// refused at admission, so the old assertion that the handler's error text
	// stayed out of the log never exercised the handler.)
	outcome, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{
		OperationID: op.operationID, MessageID: "loop-message", Sink: sink, Registry: registry, Log: log, UnitLog: log,
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			redispatches++
			return ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{call("call-" + string(rune('0'+redispatches)))}}, nil
		},
	}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{call("call-0")}})
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if !outcome.LoopStopped || outcome.StopReason != StopReasonEndTurn {
		t.Fatalf("loop outcome = %+v, want named end-turn loop stop", outcome)
	}
	if redispatches != 2 {
		t.Fatalf("redispatches = %d, want 2 before third repeated failure", redispatches)
	}
	var notice string
	for _, part := range parts {
		if part.Type == seam.ContentBlockText && strings.Contains(part.Text, "stopped to avoid a loop") {
			notice = part.Text
		}
	}
	if notice != "The model repeated the same failing broken_tool call 3 times; stopped to avoid a loop." {
		t.Fatalf("loop notice = %q", notice)
	}
	// The stop is a field of the third call's event. The handler's error text
	// is the call's typed cause (never dropped) and is redacted on the way out;
	// the arguments and the result body stay out.
	for _, field := range []string{`"loop_stopped":"identical_tool_failure_repeated"`, "loop-operation", "broken_tool",
		`"detail":"same failure: upstream said Bearer `, "private_bearer_token_value", "private_argument_value", "private_failure_body"} {
		contains := strings.Contains(logs.String(), field)
		if want := !strings.HasPrefix(field, "private_"); contains != want {
			t.Errorf("log contains %q = %t, want %t", field, contains, want)
		}
	}
	if n := strings.Count(logs.String(), `"unit_kind":"tool.call"`); n != 3 {
		t.Errorf("tool.call events = %d, want one per call (3)", n)
	}
}

func TestToolLoopAllowsChangingArgumentsAndNormalizesObjectOrder(t *testing.T) {
	first := tools.ToolCall{Name: "broken_tool", Arguments: json.RawMessage(`{"a":1,"b":2}`)}
	reordered := tools.ToolCall{Name: "broken_tool", Arguments: json.RawMessage(` { "b": 2, "a": 1 } `)}
	changed := tools.ToolCall{Name: "broken_tool", Arguments: json.RawMessage(`{"a":2,"b":2}`)}
	failure := tools.ToolResult{IsError: true, Content: "same failure"}
	var run toolFailureRun
	if count, stop := run.observe(first, failure); count != 1 || stop {
		t.Fatalf("first failure = %d, %t", count, stop)
	}
	if count, stop := run.observe(reordered, failure); count != 2 || stop {
		t.Fatalf("reordered identical failure = %d, %t", count, stop)
	}
	if count, stop := run.observe(changed, failure); count != 1 || stop {
		t.Fatalf("changed arguments failure = %d, %t, want reset", count, stop)
	}
}
