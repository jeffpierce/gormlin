package workercontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type projectionControl struct {
	command    seam.LiveControlCommand
	inspection seam.WorkerControlInspection
}

func (c projectionControl) ControlLive(context.Context, seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	return c.command, nil
}
func (c projectionControl) ReadLiveControl(context.Context, seam.LiveControlActor, seam.OpaqueID) (seam.LiveControlCommand, error) {
	return c.command, nil
}
func (c projectionControl) QueryLiveControl(context.Context, seam.LiveControlActor, seam.OpaqueID) (seam.LiveControlTarget, error) {
	return *c.inspection.Target, nil
}
func (c projectionControl) InspectWorkerControl(context.Context, seam.LiveControlActor, seam.OpaqueID) (seam.WorkerControlInspection, error) {
	return c.inspection, nil
}
func (projectionControl) LiveControlHistory(context.Context, seam.LiveControlActor, seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	return nil, nil
}

func TestWorkerRepliesProjectControlAndQueryWithoutLosingReadDetail(t *testing.T) {
	text := strings.Repeat("steer-secret-", 160)
	target := projectionTarget()
	command := seam.LiveControlCommand{CommandID: "command-1", ReceiptID: "receipt-1", Action: seam.LiveControlSteer,
		Text: text, Actor: seam.LiveControlActor{PrincipalID: "actor"}, OriginalActor: seam.LiveControlActor{PrincipalID: "actor"},
		Target: target, State: seam.LiveControlIssued, Result: &seam.LiveControlResult{State: seam.LiveControlAcknowledged,
			Reason: "steer_acknowledged", Disposition: "acted", Issued: true, Acknowledged: true,
			SteerDelivery: &seam.QueuedSteerDelivery{Mode: "graceful", Boundary: "tool_round", QueueSequence: 3}, Target: target}}
	inspection := seam.WorkerControlInspection{RequestedOperationID: target.OperationID, IdentityKind: "accepted_operation",
		AcceptedOperationID: target.OperationID, Conversation: target.Conversation, State: "running", Live: true,
		Reason: "exact_accepted_operation_is_live", Target: &target}
	control := projectionControl{command: command, inspection: inspection}

	steer := invokeWorkerTool(t, control, `{"action":"steer","operation_id":"operation-1","text":`+quote(t, text)+`}`)
	var steerReply map[string]any
	if err := json.Unmarshal([]byte(steer.Content), &steerReply); err != nil {
		t.Fatal(err)
	}
	encodedFullCommand, _ := json.Marshal(command)
	oldSteer, _ := json.Marshal(map[string]any{"action": "steer", "command_id": command.CommandID, "command": command, "disposition": "acted"})
	t.Logf("worker_steer bytes before=%d after=%d", len(oldSteer), len(steer.Content))
	commandReply, _ := steerReply["command"].(map[string]any)
	if len(steer.Content) >= 1000 || strings.Contains(steer.Content, text) || commandReply["command_id"] != string(command.CommandID) ||
		commandReply["receipt_id"] != string(command.ReceiptID) || commandReply["state"] != seam.LiveControlAcknowledged || commandReply["reason"] != "steer_acknowledged" {
		t.Fatalf("steer projection missing required facts or still large/echoing text: %s", steer.Content)
	}
	for _, omitted := range []string{`"text"`, `"actor"`, `"original_actor"`, `"target"`, `"observed_provider"`} {
		if strings.Contains(steer.Content, omitted) {
			t.Fatalf("steer projection included %s: %s", omitted, steer.Content)
		}
	}

	query := invokeWorkerTool(t, control, `{"action":"query","operation_id":"operation-1"}`)
	oldQuery, _ := json.Marshal(map[string]any{"action": "query", "requested_operation_id": target.OperationID,
		"target": target, "inspection": inspection})
	t.Logf("worker_query bytes before=%d after=%d", len(oldQuery), len(query.Content))
	var queryReply map[string]any
	if err := json.Unmarshal([]byte(query.Content), &queryReply); err != nil {
		t.Fatal(err)
	}
	if strings.Count(query.Content, `"target"`) != 1 || strings.Contains(query.Content, "credential_reference_id") ||
		strings.Contains(query.Content, "credential_source") || strings.Contains(query.Content, "native_home") || strings.Contains(query.Content, "registration_id") {
		t.Fatalf("query did not return one redacted target projection: %s", query.Content)
	}
	queryTarget, _ := queryReply["target"].(map[string]any)
	for key, want := range map[string]any{"operation_id": string(target.OperationID), "conversation_id": string(target.Conversation.ConversationID),
		"dag_run_id": "run-1", "dag_task_id": "task-1", "dag_attempt_id": "attempt-1", "state": "running", "live": true,
		"reason": "exact_accepted_operation_is_live", "provider_phase": string(seam.ProviderLiveRunning), "can_steer": true,
		"can_interrupt": true, "vendor_model_id": "model-1"} {
		if queryTarget[key] != want {
			t.Fatalf("query target %s=%v, want %v: %s", key, queryTarget[key], want, query.Content)
		}
	}

	read := invokeWorkerTool(t, control, `{"action":"read","command_id":"command-1"}`)
	if err := json.Unmarshal([]byte(read.Content), &steerReply); err != nil {
		t.Fatal(err)
	}
	readCommand, _ := steerReply["command"].(map[string]any)
	if readCommand["text"] != text || readCommand["target"] == nil || readCommand["actor"] == nil ||
		readCommand["original_actor"] == nil || len(encodedFullCommand) == 0 {
		t.Fatalf("worker_read lost the full command record: %s", read.Content)
	}
}

func invokeWorkerTool(t *testing.T, control Control, args string) tools.ToolResult {
	t.Helper()
	call := tools.ToolCall{ID: "call-1", Arguments: json.RawMessage(args)}
	origin := seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: "principal"}}}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "caller-operation", ToolCallID: call.ID,
		StandingAgentID: "agent", ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: &origin})
	result, err := Handler(control)(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func projectionTarget() seam.LiveControlTarget {
	return seam.LiveControlTarget{OperationID: "operation-1", TraceID: "trace-1", AcceptedCommandID: "accepted-command",
		AcceptedReceiptID: "accepted-receipt", CredentialReferenceID: "credential-secret-reference", CredentialSource: "vault",
		NativeHome:     seam.NativeHomeAffinity{HomeID: "native-home-secret", AccountID: "native-account-secret"},
		RegistrationID: "registration-secret", Conversation: seam.ConversationCoordinate{ConversationID: "conversation-1"},
		Binding:           seam.BindingCoordinate{VendorModelID: "model-1", AccountID: "account-secret", RouteInstanceID: "route-secret"},
		Provider:          seam.ProviderLiveState{Phase: seam.ProviderLiveRunning, CanSteer: true, CanInterrupt: true, Session: seam.ProviderSession{ProviderSessionID: "provider-session-secret"}},
		ForegroundWaiters: []seam.JobWaiterTarget{{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: seam.JobTarget{JobID: "job-1", JobAttemptID: "attempt-1"}, WaiterID: "waiter-1"}}},
		DAG:               &seam.DAGWorkerTarget{RunID: "run-1", TaskID: "task-1", AttemptID: "attempt-1"}}
}

func quote(t *testing.T, value string) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(fmt.Errorf("encode test input: %w", err))
	}
	return string(raw)
}
