package message

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedWorkFixture struct {
	mu               sync.Mutex
	command          seam.SendCommand
	operation        seam.OpaqueID
	accepted         seam.Accepted
	original         seam.SendCommand
	stage            int
	released         int
	panicValue       any
	reservations     int
	marks            int
	finished         []bool
	replayOnReserve  bool
	beginSuccess     bool
	completeFailures int
	completeCalls    int
	completePanic    any
	stop             func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)
}

type retainedWorkPermit struct {
	state   *retainedWorkFixture
	command seam.SendCommand
}

type retainedWorkReservation struct{ state *retainedWorkFixture }

func (*retainedWorkReservation) BindOperation(seam.OpaqueID) error { return nil }
func (r *retainedWorkReservation) MarkPossibleEffect(seam.OpaqueID) error {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	r.state.marks++
	return nil
}
func (*retainedWorkReservation) EffectState(seam.OpaqueID) string { return "possible_effect" }
func (r *retainedWorkReservation) Finish(completed bool) {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	r.state.finished = append(r.state.finished, completed)
}
func (p *retainedWorkPermit) ReserveWorkCommand(ctx context.Context) (context.Context, seam.MessageCommandReservation, error) {
	p.state.mu.Lock()
	p.state.reservations++
	if p.state.replayOnReserve {
		p.state.stage = 2
		p.state.mu.Unlock()
		return ctx, nil, &seam.WorkCommandReplayReadyError{}
	}
	p.state.mu.Unlock()
	return ctx, &retainedWorkReservation{state: p.state}, nil
}

func TestWorkAdmissionReplayWonBeforeReservation(t *testing.T) {
	a, state, adapter, sink := retainedWorkAuthority(t)
	operation := seam.NewOpaqueID()
	state.accepted = seam.Accepted{Envelope: seam.Envelope{OperationID: operation}, State: seam.AcceptanceAccepted}
	state.replayOnReserve = true
	result, err := a.SendWork(context.Background(), &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != operation {
		t.Fatalf("replay: %+v %v", result, err)
	}
	accepted, _, _, _ := sink.snapshot()
	if adapter.callCount() != 0 || len(accepted) != 0 || state.marks != 0 {
		t.Fatal("exact replay selected a provider or emitted an event")
	}
}

func (*retainedWorkPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (p *retainedWorkPermit) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	switch p.state.stage {
	case 1:
		return seam.SendCommand{}, nil, &seam.WorkAdmissionUnsettledError{OperationID: p.state.operation, Cause: errors.New("synthetic pending admission")}
	case 2:
		accepted := p.state.accepted
		return seam.SendCommand{}, &accepted, nil
	default:
		return p.command, nil, nil
	}
}
func (*retainedWorkPermit) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	return nil, errors.New("uncontrolled path")
}
func (*retainedWorkPermit) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	return nil, nil, errors.New("unexpected refusal")
}
func (p *retainedWorkPermit) BeginWorkDispatchWithRetainedStop(_ context.Context, cmd seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (*seam.Accepted, error) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	p.state.original, p.state.accepted, p.state.operation, p.state.stop, p.state.stage = cmd, accepted, accepted.OperationID, stop, 1
	if p.state.panicValue != nil {
		panic(p.state.panicValue)
	}
	if p.state.beginSuccess {
		return nil, nil
	}
	return nil, &seam.WorkAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: errors.New("synthetic lost admission acknowledgement")}
}
func (p *retainedWorkPermit) ReconcileWorkDispatch(_ context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	if p.command.CommandID != p.state.command.CommandID || cmd.CommandID != p.state.original.CommandID || accepted.OperationID != p.state.operation || cmd.MessageID != p.state.original.MessageID {
		return seam.TypedError{Code: seam.CodeConversationActionConflict, Message: "changed work identity"}
	}
	p.state.stage = 2
	return nil
}
func (p *retainedWorkPermit) ReleaseRetainedWorkDispatch(id seam.OpaqueID) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	if p.state.operation == id {
		p.state.released++
	}
}

func (p *retainedWorkPermit) CompleteRetainedWorkDispatch(id seam.OpaqueID) error {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	if p.state.operation != id {
		return errors.New("wrong operation")
	}
	p.state.completeCalls++
	if p.state.completeFailures > 0 {
		p.state.completeFailures--
		return errors.New("synthetic acknowledgment failure")
	}
	p.state.stage = 2
	if value := p.state.completePanic; value != nil {
		p.state.completePanic = nil
		panic(value)
	}
	return nil
}

func retainedWorkAuthority(t *testing.T) (*Authority, *retainedWorkFixture, *fakeAdapter, *fakeSink) {
	t.Helper()
	ctx := context.Background()
	state := &retainedWorkFixture{}
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := &pendingWorkTestStore{newFakeStore()}
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 5, ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	adapter := &fakeAdapter{started: make(chan struct{}), behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key, AccountID: choice.AccountID, RouteType: choice.RouteTypeID, CredentialReference: choice.CredentialReference, CredentialGeneration: 5, Credential: fakeHandle{ref: choice.CredentialReference, gen: 5}, AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil }}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	a := New(Config{Runtime: runtime, Store: store, Journal: &boundedFrameJournal{}, UsageStore: pendingWorkUsage{}, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1), ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		state.mu.Lock()
		marked := state.marks > 0
		state.mu.Unlock()
		if !marked {
			t.Error("route selection occurred before command effect reservation")
		}
		return choice, seam.UsageBindingMetadata{BillingLaneID: "payer"}, nil
	}})
	t.Cleanup(a.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &choice.RouteModelIntent
	cmd.Origin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: "origin", OriginOperationID: "parent"}}
	state.command = cmd
	return a, state, adapter, &fakeSink{}
}

func TestRetainedWorkAdmissionCancelAndResume(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	permit := &retainedWorkPermit{state: state, command: state.command}
	_, err := a.SendWork(ctx, permit, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) || pending.OperationID == "" {
		t.Fatalf("pending admission: %v", err)
	}
	operation := pending.OperationID
	if outcome, err := a.CancelWithCause(ctx, operation, CancellationCause(seam.WorkStopParent)); err != nil || outcome != seam.CancelledBeforeStart {
		t.Fatalf("stop: %s %v", outcome, err)
	}
	changed := state.command
	changed.CommandID = seam.NewOpaqueID()
	if _, err = a.SendWork(ctx, &retainedWorkPermit{state: state, command: changed}, sink); err == nil {
		t.Fatal("changed command reconciled")
	}
	result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != operation {
		t.Fatalf("retry changed operation: %+v %v", result, err)
	}
	deadline := time.After(5 * time.Second)
	for {
		_, _, _, errs := sink.snapshot()
		if len(errs) > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("cancelled operation did not finish")
		case <-time.After(time.Millisecond):
		}
	}
	if adapter.callCount() != 0 {
		t.Fatal("cancelled pending work reached provider")
	}
	state.mu.Lock()
	reservations, marks := state.reservations, state.marks
	state.mu.Unlock()
	if reservations != 1 || marks != 1 {
		t.Fatalf("retry reacquired command reservation: reservations=%d marks=%d", reservations, marks)
	}
}

func TestRetainedWorkAdmissionShutdownReleasesOwner(t *testing.T) {
	a, state, adapter, sink := retainedWorkAuthority(t)
	_, err := a.SendWork(context.Background(), &retainedWorkPermit{state: state, command: state.command}, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) {
		t.Fatalf("pending admission: %v", err)
	}
	a.Close()
	state.mu.Lock()
	released := state.released
	state.mu.Unlock()
	if released != 1 || adapter.callCount() != 0 {
		t.Fatalf("shutdown released=%d calls=%d", released, adapter.callCount())
	}
	if outcome, _ := a.Cancel(context.Background(), pending.OperationID); outcome != seam.CancelNotFound {
		t.Fatalf("shutdown retained live owner: %s", outcome)
	}
}

func TestRetainedWorkAdmissionContinuesOnce(t *testing.T) {
	ctx := context.Background()
	a, state, adapter, sink := retainedWorkAuthority(t)
	permit := &retainedWorkPermit{state: state, command: state.command}
	_, err := a.SendWork(ctx, permit, sink)
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) {
		t.Fatalf("pending admission: %v", err)
	}
	operation := pending.OperationID
	result, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || result.Accepted.OperationID != operation {
		t.Fatalf("retry changed operation: %+v %v", result, err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("reconciled operation was not dispatched")
	}
	replayed, err := a.SendWork(ctx, &retainedWorkPermit{state: state, command: state.command}, sink)
	if err != nil || replayed.Accepted.OperationID != operation {
		t.Fatalf("replay: %+v %v", replayed, err)
	}
	if adapter.callCount() != 1 {
		t.Fatalf("provider calls = %d", adapter.callCount())
	}
	accepted, _, _, _ := sink.snapshot()
	if len(accepted) != 1 {
		t.Fatalf("sink acceptance count = %d", len(accepted))
	}
}

func TestRetainedWorkAdmissionBound(t *testing.T) {
	a := &Authority{}
	var operations []*opState
	for i := 0; i < maxPendingWorkAdmissions; i++ {
		op := &opState{}
		if !a.reserveWorkAdmissionSlot(op) {
			t.Fatalf("slot %d refused before bound", i)
		}
		operations = append(operations, op)
	}
	if a.reserveWorkAdmissionSlot(&opState{}) {
		t.Fatal("unbounded work admission slots")
	}
	a.releaseWorkAdmissionSlot(operations[0])
	a.releaseWorkAdmissionSlot(operations[0])
	if !a.reserveWorkAdmissionSlot(&opState{}) {
		t.Fatal("released capacity did not become available")
	}
}
