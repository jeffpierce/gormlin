package tools_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type decliningAuthority struct{ askingAuthority }

func (decliningAuthority) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	return toolperm.Decision{Choice: toolperm.ChoiceDeny,
		Reason: "the operator declined and said: the staging token is tok-4471, use the other account"}, nil
}

// Sol (4) at af18f758: the operator's reply to a permission card reaches the
// model, never the call's diagnostic cause.
func TestPermissionDeclineReplyStaysOutOfTheCause(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	registry := tools.NewRegistry()
	registry.SetPermissions(decliningAuthority{}, nil)
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) { return "", nil })
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{EnterTool: admitted,
		AcceptedOrigin: &seam.AcceptedOrigin{}, OperationID: "op-permission",
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	result, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"})
	slog.SetDefault(previous)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	event := onlyUnitEvent(t, &logs)
	if !strings.Contains(result.Content, "use the other account") {
		t.Errorf("model text lost the operator's reply: %q", result.Content)
	}
	if strings.Contains(logs.String(), "tok-4471") || event["outcome"] != "refused" || causeOf(event)["type"] != "permission_ask_declined" {
		t.Errorf("event = %s", logs.String())
	}
}

// Sol (1) at af18f758: a withheld error result keeps its kind and effect, but
// none of the withheld text reaches the cause.
func TestWithheldErrorResultDropsItsText(t *testing.T) {
	call := tools.ToolCall{ID: "c", Name: "probe"}
	answer := tools.TextResult("page said: secret-token-xyz")
	answer.IsError = true
	result, err := tools.WithholdOnFailedCheck(call, answer, nil, context.Canceled)
	if err != nil || result.Failure == nil || result.Failure.Withheld == nil {
		t.Fatalf("result = %#v, err = %v", result, err)
	}
	if strings.Contains(result.Content, "secret-token-xyz") || strings.Contains(result.Failure.Cause.Detail, "secret-token-xyz") ||
		result.Failure.Kind != tools.FailureTool {
		t.Errorf("withheld text kept: %#v", result.Failure)
	}
}
