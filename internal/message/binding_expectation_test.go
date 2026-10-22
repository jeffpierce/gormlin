package message

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func runtimeMessageAuthority(t *testing.T, revision *atomic.Uint64, runtime *providerruntime.Registry, store *fakeStore, adapter *fakeAdapter) *Authority {
	t.Helper()
	a := New(Config{Runtime: runtime, Store: store, Classifier: fakeClassifier{}, ReadConfigRevision: func(context.Context) (seam.ConfigRevision, error) {
		return seam.ConfigRevisionInt(int64(revision.Load())), nil
	}, OnTerminal: func(seam.OpaqueID) {}})
	t.Cleanup(a.Close)
	return a
}

func TestExpectedBindingMismatchRefusesBeforeAdapter(t *testing.T) {
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var revision atomic.Uint64
	revision.Store(169)
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		t.Fatal("adapter must not be called for a semantic binding mismatch")
		return seam.DispatchOutcome{}, nil
	}}
	activateUsageBinding(t, runtime, 0, 169, 1, "payer-a", adapter)
	a := runtimeMessageAuthority(t, &revision, runtime, store, adapter)
	expected := testBinding().Intent()
	expected.BillingLaneID = "payer-a"
	expected.AccountID = "different-account"
	cmd := newTestCommand("conversation", "head", 1)
	cmd.ExpectedBinding = &expected
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceRejected {
		t.Fatalf("Send = %+v, %v; want typed rejection", accepted, err)
	}
	if accepted.Error == nil || accepted.Error.Code != seam.CodeConfigInvalid {
		t.Fatalf("accepted.Error = %+v, want ERR-CONFIG-INVALID", accepted.Error)
	}
	if got := adapter.callCount(); got != 0 {
		t.Fatalf("adapter calls = %d, want 0", got)
	}
	if got := runtime.Diagnostics().Resources[0].LeaseCount; got != 0 {
		t.Fatalf("runtime lease count = %d, want 0 after refusal", got)
	}
}

func TestExpectedBindingAllowsRouteGenerationRefresh(t *testing.T) {
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var revision atomic.Uint64
	revision.Store(169)
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	adapter := &fakeAdapter{bindingID: testBindingID, started: make(chan struct{}), behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	activateUsageBinding(t, runtime, 0, 169, 1, "payer-a", adapter)
	activateUsageBinding(t, runtime, 169, 170, 2, "payer-a", adapter)
	revision.Store(170)
	a := runtimeMessageAuthority(t, &revision, runtime, store, adapter)
	expected := testBinding().Intent()
	expected.BillingLaneID = "payer-a"
	cmd := newTestCommand("conversation", "head", 1)
	cmd.ExpectedBinding = &expected
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("Send = %+v, %v; want acceptance after generation refresh", accepted, err)
	}
	if accepted.SelectedBinding.RouteGeneration != 2 {
		t.Fatalf("accepted route generation = %d, want current generation 2", accepted.SelectedBinding.RouteGeneration)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("accepted generation-refresh send never reached adapter")
	}
}

func TestExpectedBindingPayerMismatchRefusesBeforeAdapter(t *testing.T) {
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var revision atomic.Uint64
	revision.Store(169)
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		t.Fatal("adapter must not be called for a payer mismatch")
		return seam.DispatchOutcome{}, nil
	}}
	activateUsageBinding(t, runtime, 0, 169, 1, "payer-a", adapter)
	a := runtimeMessageAuthority(t, &revision, runtime, store, adapter)
	expected := testBinding().Intent()
	expected.BillingLaneID = "payer-b"
	cmd := newTestCommand("conversation", "head", 1)
	cmd.ExpectedBinding = &expected
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceRejected {
		t.Fatalf("Send = %+v, %v; want typed payer rejection", accepted, err)
	}
	if accepted.Error == nil || accepted.Error.Code != seam.CodeConfigInvalid {
		t.Fatalf("accepted.Error = %+v, want ERR-CONFIG-INVALID", accepted.Error)
	}
	if got := adapter.callCount(); got != 0 {
		t.Fatalf("adapter calls = %d, want 0", got)
	}
}
