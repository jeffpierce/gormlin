package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPolicyMessageRestoreAfterAuthorityClose(t *testing.T) {
	f := newChildRouteObserver(t)
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	applyObserverZeroTimeLimit(t, f)
	f.adapter = &policyMessageObserverAdapter{requests: make(chan seam.DispatchRequest, 2), inputs: make(chan seam.Content, 2)}
	f.activate()
	choice, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(2), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	controller, err := policypark.NewController(f.store, f.config, endpoint.PrincipalID, slog.Default())
	if err != nil {
		t.Fatal(err)
	}

	first := newPolicyMessageInvocation(t, f, choice)
	old := newPolicyMessageAuthority(t, f, first.usage, first.terminal)
	accepted, err := old.Send(f.ctx, first.command, first.sink)
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("initial send: accepted=%+v error=%v", accepted, err)
	}
	park := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, accepted.OperationID)
	assertMessageParkedWithoutEffect(t, f, first, accepted.OperationID, f.adapter.(*policyMessageObserverAdapter), old, 0)
	old.Close()
	assertRestoreRemainsNonterminal(t, f, first, accepted.OperationID)

	restored := newPolicyMessageAuthority(t, f, first.usage, first.terminal)
	if err = restored.RestorePolicyPark(f.ctx, accepted.OperationID, park.ParkID, first.sink); err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			t.Fatalf("restore original operation: code=%s source=%s cause=%s", typed.Code, typed.UnderlyingCause.Source, typed.UnderlyingCause.Type)
		}
		t.Fatalf("restore original operation: %v", err)
	}
	assertPolicyRuntimeMatchesCheckpoint(t, f, accepted.OperationID, park.ParkID)
	if first.sink.accepted.Load() != 1 || f.adapter.(*policyMessageObserverAdapter).calls.Load() != 0 {
		t.Fatalf("restore emitted acceptance or contacted provider: accepted=%d calls=%d", first.sink.accepted.Load(), f.adapter.(*policyMessageObserverAdapter).calls.Load())
	}
	ruling, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "restore-observer-send-once", Endpoint: endpoint}, ParkID: park.ParkID, Action: seam.PolicyParkSendOnce, ObservedConfigRevision: 2})
	if err != nil || ruling.State != "ready" {
		t.Fatalf("send-once ruling: receipt=%+v error=%v", ruling, err)
	}
	result := awaitPolicyMessageResult(t, first.sink)
	awaitMessageTerminal(t, first.terminal, accepted.OperationID)
	adapter := f.adapter.(*policyMessageObserverAdapter)
	if adapter.calls.Load() != 1 || first.sink.accepted.Load() != 1 || result.Outcome != seam.OutcomeCompleted || messageContentText(<-adapter.inputs) != "observer live park and resume" {
		t.Fatalf("restored operation was repeated or changed: calls=%d accepted=%d result=%+v", adapter.calls.Load(), first.sink.accepted.Load(), result)
	}
	assertPolicyMessageGrant(t, f, endpoint.PrincipalID, accepted.OperationID, ruling.CommandID)
	restored.Close()

	second := newPolicyMessageInvocation(t, f, choice)
	oldCancel := newPolicyMessageAuthority(t, f, second.usage, second.terminal)
	acceptedCancel, err := oldCancel.Send(f.ctx, second.command, second.sink)
	if err != nil || acceptedCancel.State != seam.AcceptanceAccepted {
		t.Fatalf("cancel source send: accepted=%+v error=%v", acceptedCancel, err)
	}
	cancelPark := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, acceptedCancel.OperationID)
	oldCancel.Close()
	restoredCancel := newPolicyMessageAuthority(t, f, second.usage, second.terminal)
	if err = restoredCancel.RestorePolicyPark(f.ctx, acceptedCancel.OperationID, cancelPark.ParkID, second.sink); err != nil {
		t.Fatalf("restore cancel source: %v", err)
	}
	if adapter.calls.Load() != 1 || second.sink.accepted.Load() != 1 {
		t.Fatalf("cancel restore had an effect or second acceptance: calls=%d accepted=%d", adapter.calls.Load(), second.sink.accepted.Load())
	}
	cancel, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "restore-observer-cancel", Endpoint: endpoint}, ParkID: cancelPark.ParkID, Action: seam.PolicyParkCancel, ObservedConfigRevision: 2})
	if err != nil || cancel.State != "cancel_requested" {
		t.Fatalf("cancel ruling: receipt=%+v error=%v", cancel, err)
	}
	awaitMessageTerminal(t, second.terminal, acceptedCancel.OperationID)
	assertPolicyParkCancelled(t, f, acceptedCancel.OperationID, cancelPark.ParkID)
	if adapter.calls.Load() != 1 || second.sink.accepted.Load() != 1 {
		t.Fatalf("cancel contacted provider or reaccepted: calls=%d accepted=%d", adapter.calls.Load(), second.sink.accepted.Load())
	}
	restoredCancel.Close()
}

func assertRestoreRemainsNonterminal(t *testing.T, f *childRouteObserver, call policyMessageInvocation, operation seam.OpaqueID) {
	t.Helper()
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 0 || call.sink.errors.Load() != 0 || len(call.terminal) != 0 {
		t.Fatalf("authority close terminalized the park: accepted=%d results=%d errors=%d terminals=%d", call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load(), len(call.terminal))
	}
	assertParkedDispatchRetained(t, f, operation)
}

func assertPolicyRuntimeMatchesCheckpoint(t *testing.T, f *childRouteObserver, operation, park seam.OpaqueID) {
	t.Helper()
	claim, err := f.store.ClaimPolicyPark(f.ctx, operation, park)
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			t.Fatalf("claim for runtime comparison: code=%s source=%s cause=%s", typed.Code, typed.UnderlyingCause.Source, typed.UnderlyingCause.Type)
		}
		t.Fatalf("claim for runtime comparison: %v", err)
	}
	var state struct {
		Stream struct {
			StreamID     seam.OpaqueID `json:"stream_id"`
			NextSequence int64         `json:"next_sequence"`
		} `json:"stream"`
		Canonical struct {
			WorkingTurns *seam.WorkingTurnSequence `json:"working_turns"`
		} `json:"canonical"`
	}
	if err = json.Unmarshal(claim.Checkpoint.State, &state); err != nil {
		t.Fatal(err)
	}
	runtime, err := f.store.ReadPolicyParkRuntime(f.ctx, operation, park, state.Stream.StreamID)
	if err != nil {
		t.Fatal(err)
	}
	workingMatches := reflect.DeepEqual(runtime.WorkingTurns, state.Canonical.WorkingTurns)
	if runtime.WorkingTurns == nil && runtime.WorkingRevision == 0 && state.Canonical.WorkingTurns != nil && state.Canonical.WorkingTurns.Revision == 0 {
		initial := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: claim.Command.Input}}}
		workingMatches = reflect.DeepEqual(initial, state.Canonical.WorkingTurns)
	}
	streamMatches := runtime.NextStreamSequence == state.Stream.NextSequence
	revisionMatches := runtime.WorkingRevision == claim.Checkpoint.WorkingRevision
	if !streamMatches || !revisionMatches || !workingMatches {
		t.Fatalf("checkpoint/runtime mismatch: stream_match=%t checkpoint_next=%d runtime_next=%d working_match=%t checkpoint_revision=%d runtime_revision=%d runtime_working_absent=%t",
			streamMatches, state.Stream.NextSequence, runtime.NextStreamSequence, workingMatches,
			claim.Checkpoint.WorkingRevision, runtime.WorkingRevision, runtime.WorkingTurns == nil)
	}
}

func awaitMessageTerminal(t *testing.T, terminal <-chan seam.OpaqueID, operation seam.OpaqueID) {
	t.Helper()
	select {
	case got := <-terminal:
		if got != operation {
			t.Fatalf("terminal operation changed: got %s want %s", got, operation)
		}
	case <-time.After(7 * time.Second):
		t.Fatalf("restored operation %s did not reach a terminal", operation)
	}
}

func assertPolicyParkCancelled(t *testing.T, f *childRouteObserver, operation, park seam.OpaqueID) {
	t.Helper()
	read, err := f.db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var state, outcome, dispatch string
	var active int
	if err = read.QueryRow(context.Background(), `SELECT p.state,p.terminal_outcome,d.state,d.active FROM conversation_policy_parks p
		JOIN dispatch_intents d ON d.operation_id=p.operation_id WHERE p.park_id=? AND p.operation_id=?`, string(park), string(operation)).
		Scan(&state, &outcome, &dispatch, &active); err != nil {
		t.Fatal(err)
	}
	if state != "cancelled" || outcome != string(seam.OutcomeCancelled) || dispatch != string(seam.OutcomeCancelled) || active != 0 {
		t.Fatalf("cancel did not settle actual original dispatch: park=%s outcome=%s dispatch=%s active=%d", state, outcome, dispatch, active)
	}
}
