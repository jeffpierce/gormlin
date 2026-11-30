package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

type failingWaitJobs struct{ seam.ForegroundCommandJobs }

func (failingWaitJobs) StartForeground(context.Context, context.Context, seam.JobStartIntent, seam.JobProcessSpec, seam.JobForegroundIntent) (seam.JobForegroundAdmission, error) {
	return seam.JobForegroundAdmission{}, nil
}

func (failingWaitJobs) WaitForeground(context.Context, seam.JobControlActor, seam.JobWaiterIdentity) (seam.JobForegroundResult, error) {
	return seam.JobForegroundResult{}, &jobtools.Error{Code: seam.CodeJobDenied, Message: "foreground owner unavailable; inspect retained recovery state"}
}

// Sol (3) at af18f758: once Jobs accepted the command, a failed wait leaves
// what it did unknown; the event never reads as completed and observed.
func TestForegroundWaitErrorAfterLaunchKeepsTheUnknownEffect(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	registry := tools.NewRegistry()
	registry.RegisterRich(tools.ToolDefinition{Name: "probe"}, func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		return runForeground(ctx, nil, failingWaitJobs{}, seam.JobProducer{}, seam.JobParent{}, call, Params{Command: "true"}, Prepared{}, nil)
	})
	origin := &seam.AcceptedOrigin{Kind: "gui"}
	origin.ConversationID = "conversation-1"
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1", AcceptedOrigin: origin,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	if _, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var event map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
			event = record
		}
	}
	cause, _ := event["cause"].(map[string]any)
	if event["effect_state"] != "unknown" || event["level"] != "WARN" || cause["type"] != "*jobs.Error" ||
		!strings.Contains(cause["detail"].(string), string(seam.CodeJobDenied)) {
		t.Errorf("event = %v (logs %s)", event, logs.String())
	}
}
