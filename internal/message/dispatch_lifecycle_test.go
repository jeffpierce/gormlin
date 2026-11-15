package message

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
	"testing"
	"time"
)

type blockingPreparationResolver struct{ entered chan struct{} }

func (r blockingPreparationResolver) Reference() seam.CredentialReferenceID { return "synthetic" }
func (r blockingPreparationResolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	close(r.entered)
	<-ctx.Done()
	return nil, errors.New("dependency failed after stop")
}

func TestLifecycleStopDuringPreparation(t *testing.T) {
	store, adapter := newFakeStore(), &fakeAdapter{bindingID: testBindingID}
	done := make(chan seam.OpaqueID, 1)
	a := newTestAuthority(t, store, adapter, &fakeResolver{}, func(id seam.OpaqueID) { done <- id })
	resolver := blockingPreparationResolver{make(chan struct{})}
	a.resolvers[testBindingID] = resolver
	cmd := newTestCommand("conversation", "head", 1)
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	sink := &fakeSink{}
	accepted, err := a.Send(context.Background(), cmd, sink)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-resolver.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("preparation did not start")
	}
	disposition, err := a.Cancel(context.Background(), accepted.OperationID)
	if err != nil || disposition != seam.CancelledBeforeStart {
		t.Fatalf("cancel = %s, %v", disposition, err)
	}
	waitTerminal(t, done)
	_, _, results, _ := sink.snapshot()
	if len(results) != 1 || results[0].Outcome != seam.OutcomeCancelled {
		t.Fatalf("results = %+v", results)
	}
	if adapter.callCount() != 0 {
		t.Fatal("provider ran after preparation Stop")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.recordedReceipts) != 1 || store.recordedReceipts[0].Timing.DispatchStartedAt != nil {
		t.Fatal("cancelled preparation invented dispatch timing")
	}
}

func TestLifecycleActualAttemptAvailability(t *testing.T) {
	a := newTestAuthority(t, newFakeStore(), &fakeAdapter{}, &fakeResolver{}, nil)
	actual := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{VendorModelID: "resumed-model", RouteGeneration: 9, CredentialGeneration: 8, ConfigurationRevision: 7}}
	job := &dispatchJob{op: &opState{operationID: "operation"}, routeModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{VendorModelID: "original"}}}
	var accepted, unavailable *seam.RouteModelCoordinate
	a.recordModelAccepted = func(_ context.Context, _ seam.OpaqueID, c seam.RouteModelCoordinate) error { accepted = &c; return nil }
	a.recordModelUnavailable = func(_ context.Context, _ seam.OpaqueID, c seam.RouteModelCoordinate, _ int, _ string) error {
		unavailable = &c
		return errors.New("synthetic save failure")
	}
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	_, err := a.dispatchObservedModel(context.Background(), job, adapter, seam.DispatchRequest{RouteModel: &actual}, nil)
	if err != nil || accepted == nil || *accepted != actual {
		t.Fatalf("accepted coordinate=%+v err=%v", accepted, err)
	}
	adapter.behavior = func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{Failure: &seam.TypedError{UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: "model_retired", ProviderStatus: "404"}}}, nil
	}
	result, _ := a.dispatchObservedModel(context.Background(), job, adapter, seam.DispatchRequest{RouteModel: &actual}, nil)
	if unavailable == nil || *unavailable != actual || !strings.Contains(result.Failure.Message, "could not save") {
		t.Fatalf("unavailable=%+v result=%+v", unavailable, result)
	}
}

func TestLifecycleBlockedLeaseAndCooldown(t *testing.T) {
	a := &Authority{requestPacer: newProviderPacer(0)}
	releases := 0
	sel := currentRouteSelection{provider: providerSnapshot{releaseLease: func() { releases++ }}, failure: &seam.TypedError{Code: seam.CodeBindingMissing}}
	a.memberBlock(&sel)
	sel.provider.release()
	if releases != 1 {
		t.Fatalf("release count %d", releases)
	}
	binding := testBinding()
	a.requestPacer.routes[providerKey(binding)] = providerPaceState{blockedUntil: time.Now().Add(time.Minute), blockedCause: "server_error"}
	sel = currentRouteSelection{binding: binding, provider: providerSnapshot{releaseLease: func() { releases++ }}}
	reason := a.memberBlock(&sel)
	if !strings.HasPrefix(reason, "provider_cooldown:server_error:") || strings.Contains(reason, "rate_limited") || releases != 2 {
		t.Fatalf("reason=%s releases=%d", reason, releases)
	}
}

func TestLifecycleCheckpointPreservesDispatchStart(t *testing.T) {
	started := time.Date(2026, 11, 14, 1, 2, 3, 0, time.UTC)
	for _, value := range []*time.Time{&started, nil} {
		job := &dispatchJob{op: &opState{operationID: "operation"}, dispatchStartedAt: value}
		prepared, err := makePolicyParkPreparation(job, "attempt", policyCheckpointState{Stream: policyStreamState{StreamID: "stream"}})
		if err != nil {
			t.Fatal(err)
		}
		var state policyCheckpointState
		if err = json.Unmarshal(prepared.Checkpoint.State, &state); err != nil {
			t.Fatal(err)
		}
		if value == nil {
			if state.DispatchStartedAt != nil {
				t.Fatal("legacy unknown timestamp invented")
			}
		} else if state.DispatchStartedAt == nil || !state.DispatchStartedAt.Equal(started) {
			t.Fatal("original timestamp lost")
		}
	}
}

func TestLifecycleRestoredCancelledWaitKeepsTiming(t *testing.T) {
	original := time.Date(2026, 11, 14, 1, 2, 3, 0, time.UTC)
	for _, start := range []*time.Time{&original, nil} {
		store := newFakeStore()
		a := newTestAuthority(t, store, &fakeAdapter{}, &fakeResolver{}, nil)
		sink := &fakeSink{}
		cmd := newTestCommand("conversation", "head", 1)
		op := &opState{operationID: seam.NewOpaqueID(), dispatchStarted: true, cancelRequested: true, cancellationCause: CancellationCauseOperatorStop}
		job := &dispatchJob{op: op, cmd: cmd, sink: sink, policyRestore: &policyCheckpointState{}, dispatchStartedAt: start, acceptedAt: original.Add(-time.Minute)}
		job.policyStream = newSequencedSink(sink, op.configRevision, op, cmd, "stream")
		a.runPolicyRestore(job)
		if len(store.recordedReceipts) != 1 {
			t.Fatal("missing restored receipt")
		}
		got := store.recordedReceipts[0].Timing.DispatchStartedAt
		if start == nil {
			if got != nil {
				t.Fatal("cancelled wait invented dispatch start")
			}
		} else if got == nil || !got.Equal(original) {
			t.Fatalf("start=%v want %v", got, original)
		}
		_, _, results, _ := sink.snapshot()
		if len(results) != 1 || results[0].Outcome != seam.OutcomeCancelled {
			t.Fatalf("results=%+v", results)
		}
	}
}
