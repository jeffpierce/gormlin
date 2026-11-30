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

type refusingCompletedSink struct{ *fakeSink }

func (s refusingCompletedSink) Emit(ev seam.StreamEvent) error {
	if ev.EventType == seam.StreamToolCompleted {
		return errors.New("stream store is read-only")
	}
	return s.fakeSink.Emit(ev)
}

// Re-review (E): when the tool.completed frame cannot be retained, the
// handler's own cause stays the event's cause and the retention failure
// rides beside it.
func TestRetentionFailureKeepsTheHandlerCause(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		return "", errors.New("quota exceeded for bucket reports")
	})
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, nil))
	op := &opState{operationID: "operation-unit", traceID: testTraceID, commandID: "command-unit"}
	sink := newSequencedSink(refusingCompletedSink{&fakeSink{}}, seam.ConfigRevisionInt(1), op,
		seam.SendCommand{CommandID: op.commandID, MessageID: "message-unit"}, "stream-unit")
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	_, _, err := RunToolLoop(ctx, ToolLoopParams{OperationID: op.operationID, MessageID: "message-unit",
		Sink: sink, Registry: registry, Log: log, UnitLog: log, TraceID: testTraceID,
		Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		}}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{{ID: "call-1", Name: "probe"}}})
	if err == nil {
		t.Fatal("RunToolLoop: want the retention error")
	}
	event := onlyCallEvent(t, &output)
	cause, _ := event["cause"].(map[string]any)
	fields, _ := event["fields"].(map[string]any)
	if cause["detail"] != "quota exceeded for bucket reports" || fields["retention_error_type"] != "tool_completed_retention" ||
		!strings.Contains(fields["retention_error"].(string), "read-only") || fields["tool_completed_retained"] != false {
		t.Fatalf("event = %s", output.String())
	}
}

// Re-review (F): every native host tool call ends in one host_tool.call
// event, a Stop or rejection before the registry included, and the old
// admitted/completed/rejected receipt lines are gone.
//
// Sol (6) at af18f758: the event joins the accepted operation's trace; it
// does not start a second one.
func TestNativeHostToolCallIsOneEvent(t *testing.T) {
	const operationTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) { return "ok", nil })
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for _, tc := range []struct {
		name, tool              string
		adapterCtx              context.Context
		admit                   bool
		outcome, effect, reason string
	}{
		{"stopped before admission", "probe", stopped, true, "cancelled", "none", "cancelled_before_admission"},
		{"stopped at admission", "probe", context.Background(), false, "cancelled", "none", "cancelled_at_admission"},
		{"not allowed this turn", "other", context.Background(), true, "refused", "none", "tool_not_allowed_this_turn"},
		{"ran", "probe", context.Background(), true, "completed", "committed", ""},
	} {
		var output bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&output, nil))
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-native",
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
		admit := func(context.Context) bool { return tc.admit }
		host := hostToolsControl(ctx, registry, log, admit, nil, []seam.ToolDefinition{{Name: "probe"}}, "", operationTrace)
		result, err := host.Execute(tc.adapterCtx, seam.ToolCall{ID: "native-call", Name: tc.tool})
		if err != nil || result.ToolCallID != "native-call" || result.StartedAt == nil {
			t.Fatalf("%s: result=%v err=%v", tc.name, result, err)
		}
		var events []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
				events = append(events, record)
			}
		}
		if len(events) != 1 || events[0]["unit_kind"] != UnitKindHostToolCall {
			t.Fatalf("%s: events = %s", tc.name, output.String())
		}
		cause, _ := events[0]["cause"].(map[string]any)
		if events[0]["outcome"] != tc.outcome || events[0]["effect_state"] != tc.effect ||
			(tc.reason != "" && cause["type"] != tc.reason) || events[0]["operation_id"] != "op-native" ||
			events[0]["trace_id"] != operationTrace {
			t.Errorf("%s: event = %v", tc.name, events[0])
		}
		if strings.Contains(output.String(), "receipt") || strings.Contains(output.String(), "host tool rejected") {
			t.Errorf("%s: old line still written: %s", tc.name, output.String())
		}
	}
}
