package main

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPolicyMessageParkWaitResumeAndShutdown(t *testing.T) {
	f := newChildRouteObserver(t)
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	applyObserverZeroTimeLimit(t, f)
	adapter := &policyMessageObserverAdapter{requests: make(chan seam.DispatchRequest, 2), inputs: make(chan seam.Content, 2)}
	f.adapter = adapter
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
	firstAuthority := newPolicyMessageAuthority(t, f, first.usage, first.terminal)
	firstAccepted, err := firstAuthority.Send(f.ctx, first.command, first.sink)
	if err != nil || firstAccepted.State != seam.AcceptanceAccepted {
		t.Fatalf("first message admission: accepted=%+v error=%v", firstAccepted, err)
	}
	firstPark := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, firstAccepted.OperationID)
	assertMessageParkedWithoutEffect(t, f, first, firstAccepted.OperationID, adapter, firstAuthority, 0)
	ruling, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-message-send-once", Endpoint: endpoint}, ParkID: firstPark.ParkID,
		Action: seam.PolicyParkSendOnce, ObservedConfigRevision: 2})
	if err != nil || ruling.State != "ready" {
		t.Fatalf("send-once ruling: receipt=%+v error=%v", ruling, err)
	}
	firstResult := awaitPolicyMessageResult(t, first.sink)
	select {
	case <-first.terminal:
	case <-time.After(5 * time.Second):
		t.Fatal("resumed original operation did not report terminal")
	}
	if adapter.calls.Load() != 1 || adapter.dispatchMarkers.Load() != 1 || adapter.effectMarkers.Load() != 1 {
		t.Fatalf("one-shot resume dispatch counts: calls=%d dispatch_markers=%d effect_markers=%d",
			adapter.calls.Load(), adapter.dispatchMarkers.Load(), adapter.effectMarkers.Load())
	}
	acceptedEvent := <-first.sink.acceptedEvents
	if got := messageContentText(*acceptedEvent.Input); got != "observer live park and resume" || messageContentText(<-adapter.inputs) != got ||
		firstResult.Outcome != seam.OutcomeCompleted {
		t.Fatalf("resumed request changed or repeated original input: accepted=%q result=%+v", got, firstResult)
	}
	if first.sink.accepted.Load() != 1 || first.sink.results.Load() != 1 || first.sink.errors.Load() != 0 {
		t.Fatalf("original accepted/terminal count changed: accepted=%d results=%d errors=%d",
			first.sink.accepted.Load(), first.sink.results.Load(), first.sink.errors.Load())
	}
	assertPolicyMessageGrant(t, f, endpoint.PrincipalID, firstAccepted.OperationID, ruling.CommandID)
	firstAuthority.Close()

	second := newPolicyMessageInvocation(t, f, choice)
	secondAuthority := newPolicyMessageAuthority(t, f, second.usage, second.terminal)
	secondAccepted, err := secondAuthority.Send(f.ctx, second.command, second.sink)
	if err != nil || secondAccepted.State != seam.AcceptanceAccepted {
		t.Fatalf("shutdown message admission: accepted=%+v error=%v", secondAccepted, err)
	}
	secondPark := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, secondAccepted.OperationID)
	assertMessageParkedWithoutEffect(t, f, second, secondAccepted.OperationID, adapter, secondAuthority, 1)
	closed := make(chan struct{})
	go func() { secondAuthority.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(8 * time.Second):
		// Close already requested shutdown cancellation. Cancel is an additional
		// cleanup nudge only on the failing path so a regression cannot hang go test.
		_, _ = secondAuthority.Cancel(context.Background(), secondAccepted.OperationID)
		t.Fatal("closing a parked message authority exceeded the bounded shutdown window")
	}
	assertParkedDispatchRetained(t, f, secondAccepted.OperationID)
	page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: endpoint.PrincipalID, OperationID: secondAccepted.OperationID})
	if err != nil || len(page.Items) != 1 || page.Items[0].ParkID != secondPark.ParkID || page.Items[0].State != "parked" {
		t.Fatalf("shutdown settled or changed the pending park: page=%+v error=%v", page, err)
	}
	if adapter.calls.Load() != 1 || second.sink.accepted.Load() != 1 || second.sink.results.Load() != 0 || second.sink.errors.Load() != 0 {
		t.Fatalf("shutdown contacted adapter or terminalized the park: adapter_calls=%d accepted=%d results=%d errors=%d",
			adapter.calls.Load(), second.sink.accepted.Load(), second.sink.results.Load(), second.sink.errors.Load())
	}
}
