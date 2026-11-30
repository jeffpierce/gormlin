package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type completionReceiptSink struct {
	fakeSink
	failCompletion bool
}

func (s *completionReceiptSink) Emit(event seam.StreamEvent) error {
	if s.failCompletion && event.EventType == seam.StreamToolCompleted {
		return errors.New("completion retention unavailable")
	}
	return s.fakeSink.Emit(event)
}

func TestToolCallEventSeparatesRetention(t *testing.T) {
	for _, failRetention := range []bool{false, true} {
		name := "retained"
		if failRetention {
			name = "retention failed after effect"
		}
		t.Run(name, func(t *testing.T) {
			var output bytes.Buffer
			handler := diag.New(slog.NewJSONHandler(&output, nil))
			// No debug module is enabled and the level is the WARN default, so ordinary
			// Info is filtered. The loop's logger carries module and op_id, as
			// Authority.logWith does.
			log := slog.New(handler).With("module", "message", seam.LogKeyOperationID, "operation-tool", "trace_id", "trace-tool")
			log.Info("ordinary debug observation")
			if output.Len() != 0 {
				t.Fatal("fixture enabled ordinary module diagnostics")
			}
			// A completed call's event is INFO and follows the floor, so read at info.
			handler.SetLevel(slog.LevelInfo)
			path := filepath.Join(t.TempDir(), "effect.txt")
			const privateBody = "private-tool-input-and-result-must-not-appear-in-logs"
			registry := tools.NewRegistry()
			registry.Register(tools.ToolDefinition{Name: "write_receipt_observation", InputSchema: json.RawMessage(`{"type":"object"}`)},
				func(context.Context, tools.ToolCall) (string, error) {
					return privateBody, os.WriteFile(path, []byte(privateBody), 0600)
				})
			down := &completionReceiptSink{failCompletion: failRetention}
			op := &opState{operationID: "operation-tool", traceID: "trace-tool", commandID: "command-tool"}
			wrapped := newSequencedSink(down, seam.ConfigRevisionInt(1), op,
				seam.SendCommand{CommandID: op.commandID, MessageID: "message-tool"}, "stream-tool")
			_, _, err := RunToolLoop(fullTierCtx(), ToolLoopParams{OperationID: op.operationID,
				MessageID: "message-tool", Sink: wrapped, Registry: registry, Log: log,
				UnitLog: slog.New(handler), TraceID: testTraceID,
				Redispatch: func(context.Context, []seam.ContentBlock) (ToolLoopOutcome, error) {
					if failRetention {
						t.Fatal("redispatch occurred after failed result retention")
					}
					return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
				}}, ToolLoopOutcome{StopReason: StopReasonToolUse, UsageAttemptID: "attempt-tool",
				ToolCalls: []tools.ToolCall{{ID: "call-tool", Name: "write_receipt_observation",
					Arguments: json.RawMessage(`{"private":"` + privateBody + `"}`)}}})
			if (err != nil) != failRetention {
				t.Fatalf("retention failure=%t, loop error=%v", failRetention, err)
			}
			if body, readErr := os.ReadFile(path); readErr != nil || string(body) != privateBody {
				t.Fatalf("real tool effect was not preserved: %q %v", body, readErr)
			}
			if strings.Contains(output.String(), privateBody) {
				t.Fatal("tool arguments/result leaked into diagnostics")
			}
			for _, key := range []string{`"module":`, `"operation_id":`, `"trace_id":`} {
				if n := strings.Count(output.String(), key); n != 1 {
					t.Errorf("event carries %s %d times, want once: %s", key, n, output.Bytes())
				}
			}
			event := onlyCallEvent(t, &output)
			wantOutcome, wantLevel := "completed", "INFO"
			if failRetention {
				// The write happened; only tool.completed was lost.
				wantOutcome, wantLevel = "partial", "ERROR"
			}
			for key, want := range map[string]any{"level": wantLevel, "module": "message", "trace_id": testTraceID,
				"operation_id": "operation-tool", "outcome": wantOutcome, "effect_state": "committed"} {
				if event[key] != want {
					t.Errorf("event %s=%v, want %v", key, event[key], want)
				}
			}
			fields, _ := event["fields"].(map[string]any)
			for key, want := range map[string]any{"usage_attempt_id": "attempt-tool", "tool_call_id": "call-tool",
				"tool": "write_receipt_observation", "iteration": float64(1), "is_error": false,
				"tool_completed_retained": !failRetention} {
				if fields[key] != want {
					t.Errorf("event fields.%s=%v, want %v", key, fields[key], want)
				}
			}
			if elapsed, ok := event["elapsed_ms"].(float64); !ok || elapsed < 0 {
				t.Fatalf("call duration unavailable: %v", event["elapsed_ms"])
			}
			if stages, _ := event["stage_ms"].(map[string]any); stages["run"] == nil || stages["retain"] == nil {
				t.Errorf("stage timings missing: %v", event["stage_ms"])
			}
		})
	}
}
