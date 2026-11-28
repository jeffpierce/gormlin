package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// runEntered runs one call through Run with enter as the host's EnterTool and
// returns whether the handler ran and Run's one unit event, read from the log.
func runEntered(t *testing.T, enter func(context.Context, string, bool) (func(context.Context) error, error),
	handlerErr error) (bool, map[string]any, string) {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	ran := false
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		ran = true
		return "probe answer", handlerErr
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{EnterTool: enter,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	if _, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return ran, onlyUnitEvent(t, &logs), logs.String()
}

func onlyUnitEvent(t *testing.T, logs *bytes.Buffer) map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
			events = append(events, record)
		}
	}
	if len(events) != 1 {
		t.Fatalf("unit events = %d, want 1: %s", len(events), logs.String())
	}
	return events[0]
}

func causeOf(event map[string]any) map[string]any {
	cause, _ := event["cause"].(map[string]any)
	return cause
}

// Sol (4): a call Stop ended during admission records that its handler never
// ran: cancelled, effect none, not an unknown effect or a routine tool error.
func TestAdmissionStopRecordsHandlerNeverRan(t *testing.T) {
	ran, event, _ := runEntered(t, func(context.Context, string, bool) (func(context.Context) error, error) {
		return nil, &tools.NotStartedError{Message: "tool call cancelled before admission", Cause: context.Canceled}
	}, nil)
	cause := causeOf(event)
	if ran || event["outcome"] != "cancelled" || event["effect_state"] != "none" ||
		cause["type"] != "cancelled_before_handler" || cause["code"] != string(seam.CodeCancelled) {
		t.Fatalf("ran=%t event=%v", ran, event)
	}
}

// Flash (6): a completion fence that fails or panics withholds the handler's
// result, so the call is a host fault with an unknown effect at ERROR.
func TestCompletionFenceFaultIsHostFailure(t *testing.T) {
	for typ, complete := range map[string]func(context.Context) error{
		"completion_fence_failed":   func(context.Context) error { return errors.New("host call count drifted") },
		"completion_fence_panicked": func(context.Context) error { panic("fence bug") },
	} {
		ran, event, _ := runEntered(t, func(context.Context, string, bool) (func(context.Context) error, error) {
			return complete, nil
		}, nil)
		if !ran || event["level"] != "ERROR" || event["outcome"] != "failed" || event["effect_state"] != "unknown" ||
			causeOf(event)["type"] != typ || event["fields"].(map[string]any)["failure_kind"] != "host" {
			t.Errorf("%s: ran=%t event=%v", typ, ran, event)
		}
	}
}

// Flash (7): credential forms in handler error text are scrubbed from the
// cause's detail and chain; the rest of the error stays readable.
func TestCauseDetailScrubsCredentialForms(t *testing.T) {
	inner := errors.New("upstream sent Cookie: session=SYNTH-COOKIE-77; theme=dark")
	mid := fmt.Errorf("retry with --password SYNTH-PASS-11 against postgres://svc:SYNTH-DB-22@db.test/app: %w", inner)
	err := fmt.Errorf("fetch https://alice:SYNTH-URL-33@example.test/a and https://SYNTH-TOKEN-44@git.test/r: %w", mid)
	_, event, logs := runEntered(t, nil, err)
	for _, secret := range []string{"SYNTH-COOKIE-77", "SYNTH-PASS-11", "SYNTH-DB-22", "SYNTH-URL-33", "SYNTH-TOKEN-44"} {
		if strings.Contains(logs, secret) {
			t.Errorf("log keeps %s: %s", secret, logs)
		}
	}
	cause := causeOf(event)
	detail, _ := cause["detail"].(string)
	chain := fmt.Sprint(cause["chain"])
	for _, kept := range []string{"fetch https://", "example.test/a", "git.test/r", "retry with --password", "db.test/app"} {
		if !strings.Contains(detail, kept) {
			t.Errorf("detail lost %q: %s", kept, detail)
		}
	}
	if !strings.Contains(chain, "upstream sent Cookie:") || strings.Count(chain, "<redacted>") < 4 {
		t.Errorf("chain = %s", chain)
	}
}

// Sol (5): result text is never the cause's detail, whoever wrote it: an MCP
// result's text and an error-code prefix give the code alone.
func TestResultTextNeverBecomesCauseDetail(t *testing.T) {
	remote := "remote _meta says: SYNTH-REMOTE-55 call me\nsecond line"
	var logs bytes.Buffer
	for name, result := range map[string]tools.ToolResult{
		"mcp__srv__lookup": {IsError: true, Content: remote, Blocks: []tools.Block{{Type: tools.BlockTypeText, Text: remote}}},
		"fs":               {IsError: true, Content: "ERR-FS-OUTSIDE-ROOT: SYNTH-REMOTE-55 escapes"},
	} {
		logs.Reset()
		_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		tools.RecordCall(unit, tools.ToolCall{Name: name}, result)
		unit.End(nil)
		if strings.Contains(logs.String(), "SYNTH-REMOTE-55") || causeOf(onlyUnitEvent(t, &logs))["detail"] != nil {
			t.Errorf("%s: result text reached the event: %s", name, logs.String())
		}
	}
}
