package main

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// The completed predecessor is a compaction closeout, not the child's final
// work-run result. Stop must fence the handoff gap and create one cancelled
// source on the original child origin without changing the accepted receipt.
func TestOperatorStopFencesRolloverGapAndCapturesCancelledRun(t *testing.T) {
	f := newChildRouteObserver(t)
	adapter := &childObserverAdapter{request: make(chan seam.DispatchRequest, 1)}
	f.adapter = adapter
	child, err := f.spawn("stop-gap-child", nil, "Controlled child closeout")
	if err != nil {
		t.Fatal(err)
	}
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID,
		ProducerRevision: 1, Target: child.Child, ExpectedConfigRevision: child.ConfigRevision})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	terminal := make(chan seam.OpaqueID, 1)
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: usage.NewStore(f.db, nil), ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{},
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, e := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, e
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	result, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || result.Accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("initial child operation: %+v %v", result, err)
	}
	select {
	case <-terminal:
	case <-time.After(5 * time.Second):
		authority.Close()
		t.Fatal("child closeout did not finish")
	}
	authority.Close()
	closeout, err := f.store.ReadWorkInvocation(f.ctx, producer, child.WorkOriginID)
	if err != nil || closeout.Result == nil || closeout.Result.Outcome != seam.OutcomeCompleted {
		t.Fatalf("compaction closeout was not retained: %+v %v", closeout.Result, err)
	}
	finished, err := f.store.StopChildForOperator(f.ctx, f.origin.Endpoint.PrincipalID, child.WorkOriginID)
	if err != nil || finished.Disposition != "already_finished" || finished.WorkStop != nil {
		t.Fatalf("stop rewrote a finished child without a rollover: %+v %v", finished, err)
	}
	rolloverTx, err := f.db.BeginWrite(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rolloverTx.Exec(f.ctx, `INSERT INTO conversation_context_rollovers(command_id,predecessor_conversation_id,request_json,request_digest,phase,cause,trigger,source_digest,source_operation_id,prepared_session,prepared_handoff,profile,scope_json,writer_json,attachment_json,predecessor_json,successor_json,commit_json,session_memory_ref,handoff_memory_ref,bootstrap,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, "stop-gap-rollover", child.Child.ConversationID, "{}", "digest", "handoff_ready", "", "test", "digest", result.Accepted.OperationID, "session", "handoff", "", "{}", "{}", "{}", "{}", nil, nil, "", "", "", time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err = rolloverTx.Commit(); err != nil {
		t.Fatal(err)
	}
	stop, err := f.store.StopChildForOperator(f.ctx, f.origin.Endpoint.PrincipalID, child.WorkOriginID)
	if err != nil || stop.Disposition != "cancel_requested" || stop.WorkStop == nil || stop.Invocation == nil ||
		stop.Invocation.Accepted.OperationID != result.Accepted.OperationID || stop.WorkStop.InvocationSequence != 1 {
		t.Fatalf("operator stop missed the exact predecessor in the handoff gap: %+v %v", stop, err)
	}
	continuation := plan
	continuation.CommandID = "stop-gap-continuation"
	continuation.Sequence = 2
	continuation.PreviousOperationID = result.Accepted.OperationID
	continuation.RolloverCommandID = "stop-gap-rollover"
	contAdmission, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, continuation)
	if err != nil {
		t.Fatal(err)
	}
	_, _, refusal := contAdmission.Prepare(f.ctx)
	var typed seam.TypedError
	if !isTypedCause(refusal, &typed, "work_origin_operator_stop") {
		t.Fatalf("same-origin continuation crossed the stop fence: %v", refusal)
	}
	page, err := f.store.ReadChildOutcomeSources(f.ctx, producer, child.WorkOriginID, "", 25)
	if err != nil || len(page.Sources) != 1 || page.Sources[0].Source.Kind != "operator_work_stop" || page.Sources[0].Source.OperationID != result.Accepted.OperationID {
		t.Fatalf("rollover closeout leaked as final or cancelled source is missing: %+v %v", page, err)
	}
	captured, err := f.store.CaptureChildResult(f.ctx, producer, seam.ChildResultCaptureCommand{CommandID: "stop-gap-capture", ProducerRevision: 1,
		ChildWorkOriginID: child.WorkOriginID, Source: page.Sources[0].Source})
	if err != nil || captured.Outcome != seam.OutcomeCancelled || captured.Source.Kind != "operator_work_stop" || captured.InvocationID != "" {
		t.Fatalf("operator stop did not produce one honest cancelled work-run result: %+v %v", captured, err)
	}
}

func TestOperatorStopKeepsActualCompletionWhenProviderFinishes(t *testing.T) {
	f := newChildRouteObserver(t)
	adapter := &childContinuationObserverAdapter{requests: make(chan seam.DispatchRequest, 2), release: make(chan struct{})}
	f.adapter = adapter
	child, err := f.spawn("stop-completion-wins", nil, "Controlled child completion")
	if err != nil {
		t.Fatal(err)
	}
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID,
		ProducerRevision: 1, Target: child.Child, ExpectedConfigRevision: child.ConfigRevision})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	terminal := make(chan seam.OpaqueID, 1)
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: usage.NewStore(f.db, nil), ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{},
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, e := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, e
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	result, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || result.Accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("accepted child operation: %+v %v", result, err)
	}
	select {
	case <-adapter.requests:
	case <-time.After(5 * time.Second):
		authority.Close()
		t.Fatal("provider did not reach its active boundary")
	}
	stop, err := f.store.StopChildForOperator(f.ctx, f.origin.Endpoint.PrincipalID, child.WorkOriginID)
	if err != nil || stop.Disposition != "cancel_requested" || stop.WorkStop == nil || stop.Invocation == nil {
		close(adapter.release)
		authority.Close()
		t.Fatalf("stop intent was not durably recorded: %+v %v", stop, err)
	}
	close(adapter.release)
	select {
	case <-terminal:
	case <-time.After(5 * time.Second):
		authority.Close()
		t.Fatal("provider terminal result did not arrive")
	}
	authority.Close()
	retained, err := f.store.ReadWorkInvocation(f.ctx, producer, child.WorkOriginID)
	if err != nil || retained.Result == nil || retained.Result.Outcome != seam.OutcomeCompleted {
		t.Fatalf("provider completion was not retained: %+v %v", retained.Result, err)
	}
	page, err := f.store.ReadWorkerRoster(f.ctx, f.origin.Endpoint.PrincipalID, "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range page.Rows {
		if row.WorkOriginID == child.WorkOriginID {
			if row.State != seam.WorkerRosterCompleted || retained.TerminalAt == nil || row.FinishedAt == nil || !row.FinishedAt.Equal(*retained.TerminalAt) || row.Reason != "retained_terminal_receipt" {
				t.Fatalf("operator intent overwrote the actual terminal outcome: %+v", row)
			}
			return
		}
	}
	t.Fatalf("stopped child %s was absent from its roster page", child.WorkOriginID)
}

func isTypedCause(err error, out *seam.TypedError, cause string) bool {
	if err == nil {
		return false
	}
	value, ok := err.(seam.TypedError)
	if !ok || value.UnderlyingCause.Type != cause {
		return false
	}
	*out = value
	return true
}
