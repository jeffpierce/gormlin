package workercontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type projectionControl struct {
	command    seam.LiveControlCommand
	inspection seam.WorkerControlInspection
	beginCalls *int
}

func (c projectionControl) ControlLive(_ context.Context, begin seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	if c.beginCalls != nil {
		*c.beginCalls = *c.beginCalls + 1
	}
	command := c.command
	command.CommandID, command.ReceiptID = begin.CommandID, seam.NewOpaqueID()
	command.Target.OperationID = begin.Target.OperationID
	return command, nil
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
	text := strings.Repeat("s", 2000)
	target := projectionTarget()
	command := seam.LiveControlCommand{CommandID: "command-1", ReceiptID: "receipt-1", Action: seam.LiveControlSteer,
		Text: text, Actor: seam.LiveControlActor{PrincipalID: "actor"}, OriginalActor: seam.LiveControlActor{PrincipalID: "actor"},
		Target: target, State: seam.LiveControlIssued, Result: &seam.LiveControlResult{State: seam.LiveControlAcknowledged,
			Reason: "steer_acknowledged", Disposition: "acted", Issued: true, Acknowledged: true,
			SteerDelivery: &seam.QueuedSteerDelivery{Mode: seam.SteerDeliveryQueuedBoundary, Boundary: "tool_round", QueueSequence: 3}, Target: target}}
	inspection := seam.WorkerControlInspection{RequestedOperationID: target.OperationID, IdentityKind: "accepted_operation",
		AcceptedOperationID: target.OperationID, Conversation: target.Conversation, State: "running", Live: true,
		Reason: "exact_accepted_operation_is_live", RetainedActive: true, ResultAvailable: true, Outcome: seam.OutcomeCompleted, Target: &target}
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
	if len(text) != 2000 || len(steer.Content) >= 1000 || strings.Contains(steer.Content, text) || commandReply["command_id"] == "" ||
		commandReply["receipt_id"] == "" || commandReply["state"] != seam.LiveControlAcknowledged || commandReply["reason"] != "steer_acknowledged" {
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
	if strings.Count(query.Content, `"target"`) != 1 || !strings.Contains(query.Content, `"outcome":"completed"`) || !strings.Contains(query.Content, `"result_available":true`) || strings.Contains(query.Content, "credential_reference_id") ||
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

func TestControlRoutesIgnoreUnusedFields(t *testing.T) {
	for _, tc := range []struct {
		action, args, ignored string
	}{
		{"stop", `{"action":"stop","operation_id":"operation-1","text":{"ignored":true},"detail":true}`, "[detail text]"},
		{"steer", `{"action":"steer","operation_id":"operation-1","text":"correct","detail":true}`, "[detail]"},
		{"detach", `{"action":"detach","operation_id":"operation-1","waiter_id":"waiter-1","text":"unused","detail":true}`, "[detail text]"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(old) })

			target := projectionTarget()
			control := projectionControl{command: seam.LiveControlCommand{Action: seam.LiveControlAction(tc.action), Target: target,
				Result: &seam.LiveControlResult{State: seam.LiveControlAcknowledged, Target: target}}}
			result := invokeWorkerTool(t, control, tc.args)
			log := logs.String()
			if result.Content == "" || strings.Contains(result.Content, "field is not allowed") ||
				strings.Contains(result.Content, "unused") || strings.Count(log, "worker_control ignored unused arguments") != 1 ||
				!strings.Contains(log, tc.ignored) || !strings.Contains(log, "cause=field_not_used_by_action") || !strings.Contains(log, "receipt=true") {
				t.Fatalf("%s route returned ignored-field cause or failed to log it once: result=%+v log=%s", tc.action, result, log)
			}
		})
	}
	var schema struct {
		AdditionalProperties bool `json:"additionalProperties"`
	}
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil || !schema.AdditionalProperties {
		t.Fatalf("worker_control schema blocks unused fields: schema=%s err=%v", Definition().InputSchema, err)
	}
	if !strings.Contains(Definition().Description, "Only unused text, detail, limit, before_sequence, decision, title, intent and reason fields are ignored and logged") {
		t.Fatalf("worker_control description omits ignored-field behavior: %s", Definition().Description)
	}
}

func TestControlRoutesRefuseSelectorsOnStop(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"job_id", "worker_control field is not valid for stop: job_id"},
		{"waiter_id", "worker_control field is not valid for stop: waiter_id"},
		{"mode", "worker_control field is not valid for stop: mode"},
		{"attempt_id", "worker_control field is not valid for stop: attempt_id"},
		{"version", "worker_control field is not valid for stop: version"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			field := tc.field
			calls := 0
			control := projectionControl{beginCalls: &calls}
			call := tools.ToolCall{ID: "call-1", Arguments: json.RawMessage(
				`{"action":"stop","operation_id":"operation-1","` + field + `":"selected"}`,
			)}
			origin := seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{
				Producer: seam.WorkProducerIdentity{PrincipalID: "principal"},
			}}
			ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
				OperationID: "caller-operation", ToolCallID: call.ID, StandingAgentID: "agent",
				ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: &origin,
			})
			_, err := Handler(control)(ctx, call)
			if err == nil || !strings.Contains(err.Error(), tc.want) || calls != 0 {
				t.Fatalf("stop with %s did not fail before the broad stop route: err=%v control_calls=%d", field, err, calls)
			}
		})
	}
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

func TestWorkerQueryKeepsRetainedStatusWithoutUnqualifiedTarget(t *testing.T) {
	inspection := seam.WorkerControlInspection{RequestedOperationID: "operation-retained", IdentityKind: "accepted_operation",
		AcceptedOperationID: "operation-retained", State: "completed", ResultAvailable: true,
		Outcome: seam.OutcomeFailed, Live: false, Reason: "retained_result_only",
		LiveFailure: &seam.WorkerControlQueryFailure{Code: "ERR-LIVE-UNAVAILABLE", Message: strings.Repeat("failure detail ", 40), Source: "registry", Cause: "not_qualified"}}
	result := invokeWorkerTool(t, projectionControl{inspection: inspection}, "{\"action\":\"query\",\"operation_id\":\"operation-retained\"}")
	var reply map[string]any
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatal(err)
	}
	status, _ := reply["inspection"].(map[string]any)
	failure, _ := status["live_failure"].(map[string]any)
	if reply["target"] != nil || status["state"] != "completed" || status["outcome"] != string(seam.OutcomeFailed) ||
		status["result_available"] != true || status["live"] != false || status["reason"] != "retained_result_only" ||
		failure["code"] != "ERR-LIVE-UNAVAILABLE" || len(failure["message"].(string)) > 240 {
		t.Fatalf("unqualified query lost retained state or emitted target: %s", result.Content)
	}
}

func TestWorkerStopAndDetachRepliesKeepControlFactsAndIdentifiers(t *testing.T) {
	for _, test := range []struct {
		action string
		result seam.LiveControlResult
	}{
		{action: "stop", result: seam.LiveControlResult{State: "stopped", Reason: "terminal_observed", Issued: true, TerminalObserved: true}},
		{action: "detach", result: seam.LiveControlResult{State: "detached", Reason: "waiter_transferred", Detach: &seam.JobDetachAdmission{}}},
	} {
		t.Run(test.action, func(t *testing.T) {
			command := seam.LiveControlCommand{Action: seam.LiveControlAction(test.action), Target: projectionTarget(), Result: &test.result}
			args := "{\"action\":\"" + test.action + "\",\"operation_id\":\"operation-1\"}"
			if test.action == "detach" {
				args = "{\"action\":\"detach\",\"operation_id\":\"operation-1\",\"waiter_id\":\"waiter-1\"}"
			}
			result := invokeWorkerTool(t, projectionControl{command: command}, args)
			var reply map[string]any
			if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
				t.Fatal(err)
			}
			compact, _ := reply["command"].(map[string]any)
			if compact["command_id"] == "" || compact["receipt_id"] == "" || compact["action"] != test.action ||
				compact["operation_id"] != "operation-1" || compact["state"] != test.result.State || compact["reason"] != test.result.Reason {
				t.Fatalf("control reply missing real identifiers or result facts: %s", result.Content)
			}
			if test.action == "stop" && compact["terminal_observed"] != true {
				t.Fatalf("stop terminal state missing: %s", result.Content)
			}
			if test.action == "detach" && compact["detach_observed"] != true {
				t.Fatalf("detach observation missing: %s", result.Content)
			}
		})
	}
}

func TestWorkerDetachProjectionKeepsOnlyBoundedHistoryWarnings(t *testing.T) {
	command := seam.LiveControlCommand{Action: seam.LiveControlDetach, Target: projectionTarget(), Result: &seam.LiveControlResult{
		State: "detached", Reason: "waiter_transferred", Detach: &seam.JobDetachAdmission{Action: seam.JobAction{
			ReplayIdentityObservation: seam.JobReplayPriorTargetUnknown,
			ProgressObservation:       seam.JobProgressPriorUnknown,
			Receipt:                   seam.JobActionReceipt{ReplayIdentityUncertainties: []string{seam.JobReplayPriorTargetUnknown, "unrecognized-private-detail"}},
		}},
	}}
	result := invokeWorkerTool(t, projectionControl{command: command}, `{"action":"detach","operation_id":"operation-1","waiter_id":"waiter-1"}`)
	var reply map[string]any
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatal(err)
	}
	compact, _ := reply["command"].(map[string]any)
	observation, _ := compact["detach_observation"].(map[string]any)
	if observation["replay_identity_observation"] != seam.JobReplayPriorTargetUnknown ||
		observation["progress_observation"] != seam.JobProgressPriorUnknown ||
		!strings.Contains(result.Content, `"replay_identity_uncertainties":["prior_target_identity_unknown"]`) ||
		strings.Contains(result.Content, "unrecognized-private-detail") || strings.Contains(result.Content, "credential_reference_id") {
		t.Fatalf("detach projection lost bounded warning facts or exposed unrecognized detail: %s", result.Content)
	}
}

func TestWorkerControlFailureIsBoundedInCompactReply(t *testing.T) {
	failureMessage := strings.Repeat("failure detail ", 40)
	command := seam.LiveControlCommand{Action: seam.LiveControlStop, Target: projectionTarget(), Result: &seam.LiveControlResult{
		State: "failed", Reason: "control_failed", Failure: &seam.LiveControlFailure{Source: "authority", Code: "ERR-STOP", Message: failureMessage}}}
	result := invokeWorkerTool(t, projectionControl{command: command}, "{\"action\":\"stop\",\"operation_id\":\"operation-1\"}")
	var reply map[string]any
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatal(err)
	}
	compact, _ := reply["command"].(map[string]any)
	failure, _ := compact["failure"].(map[string]any)
	message, _ := failure["message"].(string)
	if len(message) != 240 || strings.Contains(result.Content, failureMessage) {
		t.Fatalf("control failure was not bounded: %s", result.Content)
	}
}
