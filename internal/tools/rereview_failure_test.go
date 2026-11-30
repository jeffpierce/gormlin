package tools_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type askingAuthority struct{ err error }

func (askingAuthority) Evaluate(toolperm.Request) toolperm.Verdict {
	return toolperm.Verdict{Outcome: toolperm.Ask, Source: "default", Reason: "this call needs the operator"}
}

func (a askingAuthority) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	return toolperm.Decision{}, a.err
}

func admitted(context.Context, string, bool) (func(context.Context) error, error) {
	return func(context.Context) error { return nil }, nil
}

// Re-review (D): a permission prompt that ends without an answer never ran
// the handler. A Stop is a cancellation with no effect; a prompt the host
// could not settle is a host fault with no effect, not an unknown one.
func TestPermissionPromptEndRecordsHandlerNeverRan(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, causeType string
		err                      error
	}{
		{"stopped", "cancelled", "cancelled_before_handler", context.Canceled},
		{"prompt failed", "failed", "*errors.errorString", errors.New("permission prompt store unavailable")},
	} {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		ran := false
		registry := tools.NewRegistry()
		registry.SetPermissions(askingAuthority{err: tc.err}, nil)
		registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
			ran = true
			return "", nil
		})
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{EnterTool: admitted,
			AcceptedOrigin: &seam.AcceptedOrigin{}, OperationID: "op-permission",
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
		_, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"})
		slog.SetDefault(previous)
		if err != nil {
			t.Fatalf("%s: Run: %v", tc.name, err)
		}
		event := onlyUnitEvent(t, &logs)
		if ran || event["outcome"] != tc.outcome || event["effect_state"] != "none" || causeOf(event)["type"] != tc.causeType {
			t.Errorf("%s: ran=%t event=%v", tc.name, ran, event)
		}
	}
}

// Re-review (D): a Stop during an operator wait is a cancellation, not a
// host fault. The handler's own cancellation stands when it saw the Stop;
// otherwise its result was withheld and its effect is unknown.
func TestStopDuringOperatorWaitIsACancellation(t *testing.T) {
	stoppedAtCompletion := func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { return context.Canceled }, nil
	}
	for name, handlerErr := range map[string]error{"handler finished": nil, "handler saw the Stop": context.Canceled} {
		ran, event, _ := runEntered(t, stoppedAtCompletion, handlerErr)
		fields, _ := event["fields"].(map[string]any)
		if !ran || event["outcome"] != "cancelled" || event["effect_state"] != "unknown" || fields["failure_kind"] != "cancelled" {
			t.Errorf("%s: event=%v", name, event)
		}
		if name == "handler finished" && causeOf(event)["type"] != "stopped_during_operator_wait" {
			t.Errorf("%s: cause=%v", name, causeOf(event))
		}
	}
}

type secretPanic struct{}

func (secretPanic) Error() string {
	return "dial https://deploy:hunter2@example.test token=sk-live-abc123"
}

// Re-review (C): a panic's own text reaches diagnostics only for a runtime
// fault. Any other panic value, an error included, is named by its type, and
// the late-panic line carries frames, never the raw stack.
func TestPanicDetailKeepsOnlyRuntimeFaultText(t *testing.T) {
	for name, tc := range map[string]struct {
		panicValue func()
		detail     string
	}{
		"error value":   {func() { panic(secretPanic{}) }, "panic value of type tools_test.secretPanic"},
		"runtime fault": {func() { var m map[string]int; m["x"] = 1 }, "assignment to entry in nil map"},
	} {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		registry := tools.NewRegistry()
		registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
			tc.panicValue()
			return "", nil
		})
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
		_, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"})
		slog.SetDefault(previous)
		if err != nil {
			t.Fatalf("%s: Run: %v", name, err)
		}
		event := onlyUnitEvent(t, &logs)
		if causeOf(event)["detail"] != tc.detail || strings.Contains(logs.String(), "hunter2") || strings.Contains(logs.String(), "sk-live") {
			t.Errorf("%s: %s", name, logs.String())
		}
	}

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	registry := tools.NewRegistry()
	ctx, cancel := context.WithCancel(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}}))
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		cancel()
		panic(secretPanic{})
	})
	_, _ = registry.Run(ctx, tools.ToolCall{ID: "call-late", Name: "probe"})
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(logs.String(), "after its call was released") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	out := logs.String()
	if !strings.Contains(out, "after its call was released") || !strings.Contains(out, `"frames":[`) ||
		strings.Contains(out, `"stack"`) || strings.Contains(out, "hunter2") || strings.Contains(out, "goroutine ") {
		t.Fatalf("late panic line: %s", out)
	}
}
