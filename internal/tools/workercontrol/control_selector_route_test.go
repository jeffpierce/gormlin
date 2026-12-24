package workercontrol

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type selectorRouteControl struct {
	projectionControl
	controlCalls int
	historyCalls int
}

func (c *selectorRouteControl) ControlLive(ctx context.Context, begin seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	c.controlCalls++
	return c.projectionControl.ControlLive(ctx, begin)
}

func (c *selectorRouteControl) LiveControlHistory(context.Context, seam.LiveControlActor, seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	c.historyCalls++
	return nil, nil
}

func TestControlRoutesRejectUnlistedSelectorsAndCaseVariants(t *testing.T) {
	for _, tc := range []struct{ name, args, want string }{
		{"stop_job_case", `{"action":"stop","operation_id":"operation-1","Job_ID":"job-1"}`, "use job_id"},
		{"stop_task_id", `{"action":"stop","operation_id":"operation-1","task_id":"task-1"}`, "field is not valid for stop: task_id"},
		{"steer_mode", `{"action":"steer","operation_id":"operation-1","text":"fix it","mode":"forceful"}`, "field is not valid for steer: mode"},
		{"history_attempt_case", `{"action":"history","operation_id":"operation-1","Usage_Attempt_ID":"attempt-1"}`, "use usage_attempt_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := &selectorRouteControl{}
			_, err := invokeWorkerToolRaw(t, control, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) || control.controlCalls != 0 || control.historyCalls != 0 {
				t.Fatalf("route accepted an unlisted selector: err=%v control_calls=%d history_calls=%d args=%s",
					err, control.controlCalls, control.historyCalls, tc.args)
			}
		})
	}
}

func invokeWorkerToolRaw(t *testing.T, control Control, args string) (tools.ToolResult, error) {
	t.Helper()
	call := tools.ToolCall{ID: "call-1", Arguments: json.RawMessage(args)}
	origin := seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
		Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
	}}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "caller-operation", ToolCallID: call.ID, StandingAgentID: "agent",
		ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: &origin,
	})
	return Handler(control)(ctx, call)
}
