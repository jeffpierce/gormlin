package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func fullTierContext(ctx context.Context) context.Context {
	return tools.WithExecutionContext(ctx, tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{
		Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
}

// runFailing runs one call whose handler returns err, with Run owning the unit,
// and returns the result and the run's events.
func runFailing(t *testing.T, ctx context.Context, err error) (tools.ToolResult, []map[string]any) {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "failing"}, func(context.Context, tools.ToolCall) (string, error) {
		return "", err
	})
	result, runErr := registry.Run(fullTierContext(ctx), tools.ToolCall{ID: "call-failing", Name: "failing"})
	if runErr != nil {
		t.Fatalf("Run: %v", runErr)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil {
			t.Fatalf("log line is not JSON: %s", line)
		}
		if strings.Contains(line, "untyped error") {
			t.Fatalf("cause flattened: %s", line)
		}
		if record["msg"] == "unit.end" {
			events = append(events, record)
		}
	}
	return result, events
}

func TestRunKeepsTheHandlerErrorsType(t *testing.T) {
	typed := seam.TypedError{Code: seam.CodeCancelled, Message: "operator stopped it"}
	wrappedPath := fmt.Errorf("read config: %w", &fs.PathError{Op: "open", Path: "cfg.json", Err: fs.ErrNotExist})
	deadline, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	cases := []struct {
		name     string
		err      error
		kind     tools.FailureKind
		code     seam.Code
		typ      string
		chainHas string
		outcome  string
	}{
		{"typed", fmt.Errorf("stop: %w", typed), tools.FailureCancelled, seam.CodeCancelled, "", "", "cancelled"},
		{"untyped keeps type and chain", wrappedPath, tools.FailureTool, "", "*fmt.wrapError", "open cfg.json: file does not exist", "completed"},
		{"deadline", fmt.Errorf("wait: %w", deadline.Err()), tools.FailureTimeout, "", "deadline_exceeded", "", "timeout"},
		{"canceled", fmt.Errorf("wait: %w", context.Canceled), tools.FailureCancelled, seam.CodeCancelled, "canceled", "", "cancelled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, events := runFailing(t, context.Background(), tc.err)
			if !result.IsError || result.Failure == nil {
				t.Fatalf("result = %+v", result)
			}
			f := result.Failure
			if f.Kind != tc.kind || f.Cause.Code != tc.code || (tc.typ != "" && f.Cause.Type != tc.typ) {
				t.Fatalf("failure = %+v", f)
			}
			if tc.chainHas != "" && !strings.Contains(strings.Join(f.Cause.Chain, "|"), tc.chainHas) {
				t.Errorf("chain %v lacks %q", f.Cause.Chain, tc.chainHas)
			}
			if len(events) != 1 || events[0]["unit_kind"] != tools.UnitKindToolRun || events[0]["outcome"] != tc.outcome {
				t.Fatalf("events = %v", events)
			}
			if cause, _ := events[0]["cause"].(map[string]any); cause == nil || cause["detail"] == "" {
				t.Errorf("event dropped the cause: %v", events[0])
			}
		})
	}
}

// A routine tool error and an ordinary refusal follow the floor at INFO and
// stay out of Recent problems; a refusal only the operator can clear (no tier
// was ever frozen) is WARN and marked operator-actionable.
func TestRunEventLevelsKeepRoutineErrorsOutOfProblems(t *testing.T) {
	_, events := runFailing(t, context.Background(), errors.New("file not found"))
	if len(events) != 1 || events[0]["level"] != "INFO" || events[0]["effect_state"] != "observed" {
		t.Fatalf("routine error event = %v", events)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "ok"}, func(context.Context, tools.ToolCall) (string, error) { return "", nil })
	for _, tc := range []struct {
		ctx              context.Context
		name, typ, level string
		actionable       any
	}{
		{fullTierContext(context.Background()), "missing", "tool_not_registered", "INFO", nil},
		{context.Background(), "ok", "tier_missing", "WARN", true},
	} {
		logs.Reset()
		result, _ := registry.Run(tc.ctx, tools.ToolCall{ID: "c", Name: tc.name})
		var event map[string]any
		_ = json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event)
		cause, _ := event["cause"].(map[string]any)
		if result.Failure == nil || result.Failure.Kind != tools.FailureRefused || event["msg"] != "unit.end" ||
			event["level"] != tc.level || event["operator_actionable"] != tc.actionable || cause["type"] != tc.typ {
			t.Errorf("%s: %+v %s", tc.typ, result.Failure, logs.String())
		}
	}
}

// An exec killed by its deadline exits 1 because it was killed; the cause
// names the job's outcome and reason (ported from message's receipt test).
func TestExecCauseNamesStoppedJobNotKillStatus(t *testing.T) {
	call := tools.ToolCall{Name: "exec"}
	for data, want := range map[string]string{
		`{"outcome":"cancelled","reason_code":"cancel_requested_group_stopped","exit_code":1}`: "job cancelled: cancel_requested_group_stopped",
		`{"outcome":"failed","reason_code":"exit_nonzero","exit_code":3}`:                      "command exited with status 3",
	} {
		result := tools.ToolResult{IsError: true, Content: data, Blocks: []tools.Block{{Type: tools.BlockTypeJSON, Data: []byte(data)}}}
		if _, _, cause := tools.CallOutcome(call, result); cause.Detail != want {
			t.Errorf("cause = %+v, want detail %q", cause, want)
		}
	}
	refusal := tools.ToolResult{IsError: true, Content: "ERR-FS-OUTSIDE-ROOT: path escapes the workspace\nsecond line"}
	if _, _, cause := tools.CallOutcome(tools.ToolCall{Name: "fs"}, refusal); cause.Code != "ERR-FS-OUTSIDE-ROOT" ||
		cause.Detail != "path escapes the workspace" || cause.Source != "tool.fs" {
		t.Errorf("prefixed error cause = %+v", cause)
	}
}
