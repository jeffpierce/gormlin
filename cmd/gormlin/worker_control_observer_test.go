package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/workercontrol"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type workerQueryObserverAdapter struct {
	request chan seam.DispatchRequest
	release chan struct{}
	calls   atomic.Int32
}

func (*workerQueryObserverAdapter) BindingID() seam.OpaqueID { return "" }
func (a *workerQueryObserverAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.calls.Add(1)
	a.request <- req
	select {
	case <-ctx.Done():
		return seam.DispatchOutcome{}, ctx.Err()
	case <-a.release:
	}
	content := seam.TextContent("Controlled worker query observation completed")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, err
}

type workerQueryObserverReply struct {
	Target     *seam.LiveControlTarget       `json:"target"`
	Inspection *seam.WorkerControlInspection `json:"inspection"`
	Error      *struct {
		Code                  string `json:"code"`
		Cause                 string `json:"cause"`
		ReadOnly              bool   `json:"read_only"`
		PossibleControlEffect bool   `json:"possible_control_effect"`
	} `json:"error"`
}

func observeWorkerQuery(t *testing.T, f *childRouteObserver, authority *message.Authority, callID string, operation seam.OpaqueID) workerQueryObserverReply {
	t.Helper()
	event := seam.StreamEvent{Envelope: seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: f.parent.OperationID, CreatedAt: time.Now().UTC()},
		EventType: seam.StreamToolStarted, MessageID: f.parent.MessageID, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
			ToolCall: &seam.ToolCall{ID: seam.OpaqueID(callID), Name: "worker_control"}}}}}
	payload, _ := json.Marshal(event)
	if _, err := f.store.AppendFrame(f.ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: f.parent.ConversationID},
		OperationID: f.parent.OperationID, SchemaVersion: seam.SchemaStreamEvent, EventKey: "observer-query-" + callID, Payload: payload, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.RegisterRich(workercontrol.Definition(), workercontrol.Handler(authority))
	ctx := tools.WithExecutionContext(f.ctx, tools.ExecutionContext{OperationID: f.parent.OperationID, ConfigRevision: f.parent.ConfigRevision,
		StandingAgentID: f.parent.StandingAgentID, AcceptedOrigin: &f.origin})
	args, _ := json.Marshal(map[string]any{"action": "query", "operation_id": operation})
	result, err := registry.Run(ctx, tools.ToolCall{ID: callID, Name: "worker_control", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out workerQueryObserverReply
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("non-JSON query response: %s %v", result.Content, err)
	}
	if result.IsError != (out.Error != nil) {
		t.Fatalf("error presentation disagrees with reply: %s", result.Content)
	}
	return out
}

func TestObserveWorkerQueryOriginLiveAndRetainedCompletion(t *testing.T) {
	f := newChildRouteObserver(t)
	adapter := &workerQueryObserverAdapter{request: make(chan seam.DispatchRequest, 1), release: make(chan struct{})}
	f.adapter = adapter
	child, err := f.spawn("query-child", nil, "Controlled worker")
	if err != nil {
		t.Fatal(err)
	}
	terminal := make(chan seam.OpaqueID, 1)
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: usage.NewStore(f.db, nil), ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{},
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	defer authority.Close()
	pending := observeWorkerQuery(t, f, authority, "pending-origin", child.OperationID)
	if pending.Error != nil || pending.Inspection == nil || pending.Inspection.IdentityKind != "child_origin" ||
		pending.Inspection.AcceptedOperationID != "" || pending.Target != nil {
		t.Fatalf("pending admission invented provider operation: %+v", pending)
	}
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID, ProducerRevision: 1,
		Target: child.Child, ExpectedConfigRevision: child.ConfigRevision})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || accepted.Accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("controlled admission: %+v %v", accepted, err)
	}
	select {
	case <-adapter.request:
	case <-time.After(5 * time.Second):
		_, _ = authority.Cancel(f.ctx, accepted.Accepted.OperationID)
		t.Fatal("controlled adapter did not start")
	}
	live := observeWorkerQuery(t, f, authority, "live-exact", accepted.Accepted.OperationID)
	if live.Error != nil || live.Target == nil || live.Target.OperationID != accepted.Accepted.OperationID || !live.Inspection.Live {
		close(adapter.release)
		t.Fatalf("exact live query lost mutation target: %+v", live)
	}
	origin := observeWorkerQuery(t, f, authority, "live-origin", child.OperationID)
	if origin.Error != nil || origin.Target != nil || origin.Inspection.AcceptedOperationID != accepted.Accepted.OperationID || origin.Inspection.Live {
		close(adapter.release)
		t.Fatalf("origin query silently created a mutation alias: %+v", origin)
	}
	close(adapter.release)
	select {
	case <-terminal:
	case <-time.After(5 * time.Second):
		_, _ = authority.Cancel(f.ctx, accepted.Accepted.OperationID)
		t.Fatal("controlled worker did not complete")
	}
	authority.Close()
	cold := message.New(message.Config{Store: f.store})
	defer cold.Close()
	completed := observeWorkerQuery(t, f, cold, "completed-exact", accepted.Accepted.OperationID)
	completedOrigin := observeWorkerQuery(t, f, cold, "completed-origin", child.OperationID)
	for _, value := range []workerQueryObserverReply{completed, completedOrigin} {
		if value.Error != nil || value.Target != nil || value.Inspection == nil || !value.Inspection.ResultAvailable ||
			value.Inspection.Outcome != seam.OutcomeCompleted || value.Inspection.AcceptedOperationID != accepted.Accepted.OperationID {
			t.Fatalf("cold completed inspection unavailable: %+v", value)
		}
	}
	missing := observeWorkerQuery(t, f, cold, "missing-worker", "no-such-worker")
	if missing.Error == nil || missing.Error.Code != "ERR-WORKER-CONTROL-TARGET-MISSING" || missing.Error.Cause != "operation_not_found" ||
		!missing.Error.ReadOnly || missing.Error.PossibleControlEffect || missing.Target != nil {
		t.Fatalf("missing query lost safe read-only cause: %+v", missing)
	}
	tx, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var mutations int
	if err := tx.QueryRow(f.ctx, `SELECT count(*) FROM live_control_commands`).Scan(&mutations); err != nil {
		t.Fatal(err)
	}
	if mutations != 0 || adapter.calls.Load() != 1 {
		t.Fatalf("queries mutated control/provider state: controls=%d calls=%d", mutations, adapter.calls.Load())
	}
	t.Logf("origin_operation=%s accepted_operation=%s pending_acceptance=absent live_exact_target=true origin_alias_target=false cold_completed_outcome=%s missing_cause=%s control_mutations=%d controlled_provider_calls=%d external_provider_calls=0",
		child.OperationID, accepted.Accepted.OperationID, completed.Inspection.Outcome, missing.Error.Cause, mutations, adapter.calls.Load())
}
