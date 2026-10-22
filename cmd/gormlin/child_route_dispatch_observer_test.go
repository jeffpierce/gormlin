package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type childObserverAdapter struct {
	calls   atomic.Int32
	request chan seam.DispatchRequest
}

func (*childObserverAdapter) BindingID() seam.OpaqueID { return "" }
func (a *childObserverAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.calls.Add(1)
	a.request <- req
	content := seam.TextContent("Controlled local provider completed")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, err
}

type childObserverClassifier struct{}

func (childObserverClassifier) Classify(ctx context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	return outcome.Classify(ctx, ev)
}

type childObserverSink struct{}

func (childObserverSink) Accepted(seam.Accepted) error { return nil }
func (childObserverSink) Result(seam.Result) error     { return nil }
func (childObserverSink) Error(seam.ErrorEvent) error  { return nil }
func (childObserverSink) Emit(seam.StreamEvent) error  { return nil }

func TestObserveChildDispatchResolvesCurrentRuntimeAndReplays(t *testing.T) {
	f := newChildRouteObserver(t)
	adapter := &childObserverAdapter{request: make(chan seam.DispatchRequest, 1)}
	f.adapter = adapter
	selected := f.selection()
	selected.VendorModelID = "explicit-not-listed"
	child, err := f.spawn("dispatch-child", &selected, "Controlled child dispatch")
	if err != nil {
		t.Fatal(err)
	}
	if child.RouteModel.CredentialGeneration != 0 {
		t.Fatal("missing inventory invented credential generation")
	}
	level := "high"
	if _, err = f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-dispatch-config", ExpectedRevision: 1,
		Source: "observer", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{ThinkingLevel: &level}}}); err != nil {
		t.Fatal(err)
	}
	f.activate()
	current, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID, ProducerRevision: 1,
		Target: child.Child, ExpectedConfigRevision: current.Revision})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	terminal := make(chan seam.OpaqueID, 1)
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store, UsageStore: usage.NewStore(f.db, nil),
		ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{},
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	defer authority.Close()
	result, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || result.Accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("send work: %+v %v", result, err)
	}
	select {
	case <-terminal:
	case <-time.After(5 * time.Second):
		_, _ = authority.Cancel(f.ctx, result.Accepted.OperationID)
		t.Fatal("controlled child did not terminate")
	}
	req := <-adapter.request
	if req.RouteModel == nil || req.RouteModel.ConfigurationRevision != current.Revision || req.Credential.Generation() != 5 ||
		req.RouteModel.CredentialGeneration != 5 || req.RouteModel.VendorModelID != selected.VendorModelID || req.RouteModel.BillingLaneID != selected.BillingLaneID {
		t.Fatalf("current dispatch changed selection or used stale facts: %+v", req.RouteModel)
	}
	replay, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || !replay.Replayed || replay.Accepted.OperationID != result.Accepted.OperationID || adapter.calls.Load() != 1 {
		t.Fatalf("dispatch replay duplicated controlled effect: %+v %v calls=%d", replay, err, adapter.calls.Load())
	}
	retained, err := f.store.ReadWorkInvocation(f.ctx, producer, child.WorkOriginID)
	if err != nil || retained.Result == nil || retained.Result.Outcome != seam.OutcomeCompleted {
		t.Fatalf("completion not durable: result=%+v err=%v", retained.Result, err)
	}
	makeLegacyOriginKindMissing(t, f.db, f.ctx, result.Accepted.OperationID)
	goalSource, err := f.store.ReadGoalChildAttributionSource(f.ctx, f.parent.OperationID, child.WorkOriginID)
	if err != nil {
		t.Fatalf("read exact child goal attribution source: %v", err)
	}
	if goalSource.OperationID != result.Accepted.OperationID || goalSource.OperationID == child.OperationID ||
		goalSource.ParentOperationID != f.parent.OperationID || goalSource.WorkOriginID != child.WorkOriginID {
		t.Fatalf("goal attribution confused admission and invocation identities: source=%+v admission=%s invocation=%s parent=%s",
			goalSource, child.OperationID, result.Accepted.OperationID, f.parent.OperationID)
	}
	t.Logf("origin=%s original_revision=%d actual_revision=%d credential_generation=%d operation=%s completed=true controlled_adapter_calls=%d external_provider_calls=0 replay_same_operation=true legacy_origin_kind_absent=true",
		child.WorkOriginID, child.RouteModel.ConfigurationRevision, req.RouteModel.ConfigurationRevision, req.Credential.Generation(), result.Accepted.OperationID, adapter.calls.Load())
}

func makeLegacyOriginKindMissing(t *testing.T, db *ledger.Ledger, ctx context.Context, operation seam.OpaqueID) {
	t.Helper()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRow(ctx, "SELECT origin_json FROM dispatch_intents WHERE operation_id=?", string(operation)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err = json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatal(err)
	}
	originValue, ok := envelope["origin"]
	origin, originOK := originValue.(map[string]any)
	workValue := origin["work"]
	work, workOK := workValue.(map[string]any)
	if !ok || !originOK || !workOK {
		t.Fatalf("work origin missing from test dispatch envelope: %s", operation)
	}
	delete(work, "origin_kind")
	updated, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "UPDATE dispatch_intents SET origin_json=? WHERE operation_id=?", string(updated), string(operation)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
