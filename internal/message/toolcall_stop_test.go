package message

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Sol (4): a call that host admission stops (Stop already requested) records
// that its handler never ran: cancelled with no effect, typed, not an untyped
// error read as a routine tool failure.
func TestAdmissionStopRecordsHandlerNeverRan(t *testing.T) {
	op := &opState{dispatchStarted: true, cancelRequested: true}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	execution := tools.ExecutionContextFrom(fullTierCtx())
	execution.EnterTool = a.enterTool(op)
	ran := false
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		ran = true
		return "", nil
	})
	output, _ := runOneCall(t, tools.WithExecutionContext(context.Background(), execution), registry,
		tools.ToolCall{ID: "call-stopped", Name: "probe"})
	event := onlyCallEvent(t, output)
	cause, _ := event["cause"].(map[string]any)
	if ran || event["outcome"] != "cancelled" || event["effect_state"] != "none" ||
		cause["type"] != "cancelled_before_handler" || cause["detail"] != "tool call cancelled before admission" {
		t.Fatalf("ran=%t event=%v", ran, event)
	}
	if strings.Contains(output.String(), "untyped error") {
		t.Errorf("cause flattened: %s", output)
	}
}

// Flash (7): the loop's own causes (retention, oversize) are scrubbed of
// credential forms in detail and chain, and keep the rest of the text.
func TestLoopCauseScrubsCredentialForms(t *testing.T) {
	inner := errors.New("store rejected Cookie: sid=SYNTH-COOKIE-88")
	err := fmt.Errorf("persist via https://bob:SYNTH-URL-99@store.test/x with --password SYNTH-PASS-66: %w", inner)
	cause := loopCause("tool_completed_retention", err)
	var logs bytes.Buffer
	_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
		diag.UnitSpec{Kind: UnitKindToolCall, Module: seam.ModuleMessage})
	unit.SetOutcome(seam.UnitOutcomePartial)
	unit.SetCause(cause)
	unit.End(nil)
	text := logs.String()
	for _, secret := range []string{"SYNTH-COOKIE-88", "SYNTH-URL-99", "SYNTH-PASS-66"} {
		if strings.Contains(text, secret) {
			t.Errorf("event keeps %s: %s", secret, text)
		}
	}
	if !strings.Contains(cause.Detail, "persist via https://") || !strings.Contains(cause.Detail, "store.test/x") ||
		!strings.Contains(strings.Join(cause.Chain, "|"), "store rejected Cookie:") {
		t.Errorf("cause lost the useful text: %+v", cause)
	}
	typed := loopCause("x", seam.TypedError{Code: "ERR-STORE", Message: "write postgres://svc:SYNTH-DB-12@db.test failed"})
	if strings.Contains(typed.Detail, "SYNTH-DB-12") {
		t.Errorf("typed cause keeps the password: %+v", typed)
	}
}

// Independent re-review (P3): a deadline that passes before admission is a
// timeout with no effect, and its cause says deadline, not cancellation.
func TestAdmissionDeadlineIsNotACancellation(t *testing.T) {
	op := &opState{dispatchStarted: true}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	execution := tools.ExecutionContextFrom(fullTierCtx())
	execution.EnterTool = a.enterTool(op)
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	ctx, cancel := context.WithDeadline(tools.WithExecutionContext(context.Background(), execution), time.Now().Add(-time.Second))
	defer cancel()
	ran := false
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		ran = true
		return "", nil
	})
	if _, err := registry.Run(ctx, tools.ToolCall{ID: "call-late", Name: "probe"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ran || strings.Contains(output.String(), "cancel") || strings.Contains(output.String(), string(seam.CodeCancelled)) ||
		!strings.Contains(output.String(), `"outcome":"timeout"`) || !strings.Contains(output.String(), `"effect_state":"none"`) ||
		!strings.Contains(output.String(), `"type":"deadline_before_handler"`) || !strings.Contains(output.String(), "tool call timed out before admission") {
		t.Fatalf("ran=%t log=%s", ran, output.String())
	}
}
