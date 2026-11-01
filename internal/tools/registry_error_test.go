package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestRegistryTypedCancellationPreservesErrorAndQualifiesOnlyInvocation(t *testing.T) {
	for _, stage := range []string{"rich", "legacy", "admission", "completion"} {
		t.Run(stage, func(t *testing.T) {
			cause := fmt.Errorf("observed wait: %w", context.Canceled)
			r := NewRegistry()
			r.RegisterRich(ToolDefinition{Name: "exec"}, func(context.Context, ToolCall) (ToolResult, error) { return ToolResult{}, cause })
			ctx := fullTierContext(context.Background())
			if stage == "legacy" {
				r.Register(ToolDefinition{Name: "exec"}, func(context.Context, ToolCall) (string, error) { return "", cause })
			}
			if stage == "admission" || stage == "completion" {
				ctx = WithExecutionContext(ctx, ExecutionContext{PermissionTier: testFullTier, EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
					if stage == "admission" {
						return nil, cause
					}
					return func(context.Context) error { return cause }, nil
				}})
			}
			got, err := r.Run(ctx, ToolCall{ID: "stopped-call", Name: "exec"})
			if err != nil || !got.IsError || got.Content != cause.Error() || len(got.Blocks) != 1 || got.Blocks[0].Text != cause.Error() {
				t.Fatalf("original error result changed: %+v, %v", got, err)
			}
			if got.Canonical == nil || !got.Canonical.IsError || got.Canonical.ToolCallID != "stopped-call" || got.Canonical.Content.Blocks[0].Text != cause.Error() {
				t.Fatalf("canonical content changed: %+v", got.Canonical)
			}
			wire, err := json.Marshal(got.Canonical)
			if err != nil {
				t.Fatal(err)
			}
			var saved struct {
				Metadata struct {
					Termination map[string]string `json:"gormlin_tool_termination"`
				} `json:"metadata"`
			}
			if err = json.Unmarshal(wire, &saved); err != nil {
				t.Fatal(err)
			}
			fact := saved.Metadata.Termination
			if fact["source"] != "internal/tools.Registry" || fact["tool_call_id"] != "stopped-call" || fact["outcome"] != "cancelled" || fact["code"] != "ERR-TOOL-CANCELLED" || len(fact) != 4 {
				t.Fatalf("exact invocation cancellation not preserved: %s", wire)
			}
		})
	}
	for _, cause := range []error{context.DeadlineExceeded, fmt.Errorf("wait: %w", context.DeadlineExceeded), errors.New("context canceled"), errors.New("exit status 7"), errors.Join(context.Canceled, context.DeadlineExceeded)} {
		got := errorToolResultFromError("failed-call", cause)
		if got.Canonical != nil || !got.IsError || got.Content != cause.Error() {
			t.Fatalf("non-cancellation reclassified: %+v", got)
		}
	}
}
