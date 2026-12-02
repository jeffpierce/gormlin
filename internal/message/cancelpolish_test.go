package message

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestLiveStopKeepsTheAgentAndControlChannel(t *testing.T) {
	a, _, op, _ := stopFixture(t, false, nil)
	turn, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	op.cancelFunc, op.cancelCauseFunc = nil, cancel
	req := stopRequest("agent-stop")
	req.Actor.StandingAgentID = "agent:prime:main"
	if _, err := a.ControlLive(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	a.live.controlWG.Wait()
	cause := dispatchCause(nil, turn)
	want := "cancelled by agent:prime:main via live_control.stop"
	if !strings.Contains(string(op.cancellationCause), want) || cause == nil || cause.Message != string(op.cancellationCause) {
		t.Fatalf("stored cancellation cause = %q; dispatch cause = %+v", op.cancellationCause, cause)
	}
}

type cancelPolishPolicyStore struct{ seam.MessageStore }

func (cancelPolishPolicyStore) ReadPolicyParkSignal(_ context.Context, operation, park seam.OpaqueID) (seam.PolicyParkSignal, error) {
	return seam.PolicyParkSignal{OperationID: operation, ParkID: park, State: "cancel_requested"}, nil
}

func TestPolicyParkRulingHasItsOwnCancelCause(t *testing.T) {
	op := testWaitingOp("op-ruling")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{op.operationID: op})
	a.store = cancelPolishPolicyStore{}
	turn, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	op.cancelCauseFunc = cancel
	if _, err := a.waitForPolicyPark(turn, &dispatchJob{op: op}, "park"); !errors.Is(err, context.Canceled) {
		t.Fatalf("policy park cancel: %v", err)
	}
	cause := dispatchCause(nil, turn)
	if !strings.Contains(string(op.cancellationCause), "policy park cancel ruling") || cause == nil || cause.Message != string(op.cancellationCause) {
		t.Fatalf("stored cancellation cause = %q; dispatch cause = %+v", op.cancellationCause, cause)
	}
}

func TestNativeToolReceiptKeepsAdapterOnlyCancelRequest(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "probe"}, func(context.Context, tools.ToolCall) (string, error) {
		t.Error("cancelled native tool reached the handler")
		return "", nil
	})
	host := hostToolsControl(context.Background(), registry, logger, func(context.Context) bool { return true },
		nil, []seam.ToolDefinition{{Name: "probe"}}, "", testTraceID)
	adapterCtx, cancel := context.WithCancelCause(context.Background())
	cancel(seam.CancelRequest{Actor: "agent:reviewer", Via: "adapter.stop", Reason: "adapter turn stopped"})
	result, err := host.Execute(adapterCtx, seam.ToolCall{ID: "native-stop", Name: "probe"})
	if err != nil || !result.IsError || result.ToolCallID != "native-stop" {
		t.Fatalf("native cancel result = %+v, %v", result, err)
	}
	var row map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &row); err != nil {
		t.Fatal(err)
	}
	fields, _ := row["fields"].(map[string]any)
	if row["outcome"] != "cancelled" || fields["cancel_requested_by"] != "agent:reviewer" || fields["cancel_via"] != "adapter.stop" ||
		!strings.Contains(out.String(), "adapter turn stopped") {
		t.Fatalf("native cancel lost adapter cause: %s", &out)
	}
}

func TestDAGTaskHoldNamesWhoCanRuleInTheWaitReceipt(t *testing.T) {
	var out bytes.Buffer
	op := testWaitingOp("op-hold")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{op.operationID: op})
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	a.log = logger
	registry := tools.NewRegistry()
	registry.MustMountFamily(tools.DAGFamily, tools.Member{
		Implicit: "task_hold", Wait: []string{"task_hold"},
		Def: tools.ToolDefinition{Name: "dag_hold", InputSchema: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string"}}}`)},
		Handler: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			return tools.TextResult("resolved"), nil
		},
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: op.operationID, EnterTool: a.enterTool(op),
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	host := hostToolsControl(ctx, registry, logger, a.hostToolAdmission(op), nil, []seam.ToolDefinition{{Name: "dag"}}, "", testTraceID)
	result, err := host.Execute(ctx, seam.ToolCall{ID: "hold-call", Name: "dag", Arguments: json.RawMessage(`{"action":"task_hold","question":"which?"}`)})
	if err != nil || result.IsError {
		t.Fatalf("DAG hold was not admitted: %+v, %v; %s", result, err, &out)
	}
	for _, line := range bytes.Split(out.Bytes(), []byte("\n")) {
		var row map[string]any
		_ = json.Unmarshal(line, &row)
		if row["decision_point"] == "operator_wait_parked" && row["level"] == "INFO" {
			if row["waiting_on"] != "operator_or_run_orchestrator" {
				t.Fatalf("DAG hold INFO named no eligible ruler: %s", line)
			}
			return
		}
	}
	t.Fatalf("no parked INFO: %s", &out)
}
