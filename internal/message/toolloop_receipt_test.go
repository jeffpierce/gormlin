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

func TestToolCompletionReceiptAtInfoSeparatesRetention(t *testing.T) {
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
			// The receipt is INFO: receipts get no floor exemption, so read it at info.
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
			for _, key := range []string{`"module":`, `"op_id":`} {
				if n := strings.Count(output.String(), key); n != 1 {
					t.Errorf("receipt carries %s %d times, want once: %s", key, n, output.Bytes())
				}
			}
			var receipt map[string]any
			if err := json.Unmarshal(output.Bytes(), &receipt); err != nil {
				t.Fatalf("expected one completion receipt at the info level: %s (%v)", output.Bytes(), err)
			}
			for key, want := range map[string]any{"receipt": true, "module": "message", "trace_id": "trace-tool",
				seam.LogKeyOperationID: "operation-tool", "usage_attempt_id": "attempt-tool", "tool_call_id": "call-tool",
				"tool": "write_receipt_observation", "iteration": float64(1), "is_error": false,
				"tool_execution_completed": true, "tool_completed_retained": !failRetention} {
				if receipt[key] != want {
					t.Errorf("receipt %s=%v, want %v", key, receipt[key], want)
				}
			}
			if duration, ok := receipt["duration_ms"].(float64); !ok || duration < 0 {
				t.Fatalf("completion duration unavailable: %v", receipt["duration_ms"])
			}
		})
	}
}
