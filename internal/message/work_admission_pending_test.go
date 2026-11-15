package message

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pendingWorkTestStore struct{ *fakeStore }

func (*pendingWorkTestStore) ReadConversationModelChoice(context.Context, seam.SurfaceEndpoint, seam.OpaqueID, *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	return seam.ConversationModelChoice{}, nil
}
func (*pendingWorkTestStore) SetConversationModelChoice(context.Context, seam.SetConversationModelChoiceCommand) (seam.ConversationModelChoice, error) {
	return seam.ConversationModelChoice{}, nil
}
func (*pendingWorkTestStore) ReadConversationEffortOverride(context.Context, seam.SurfaceEndpoint, seam.OpaqueID) (string, error) {
	return "", nil
}
func (*pendingWorkTestStore) SetConversationModelEffort(context.Context, seam.SetConversationModelEffortCommand) (seam.ConversationModelChoice, error) {
	return seam.ConversationModelChoice{}, nil
}

type pendingWorkUsage struct{}

func (pendingWorkUsage) BeginAttempt(context.Context, seam.UsageAttribution) error { return nil }
func (pendingWorkUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error {
	return nil
}
func (pendingWorkUsage) Observe(context.Context, seam.OpaqueID, seam.UsageObservation) error {
	return nil
}
func (pendingWorkUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	return nil
}

type pendingWorkPermit struct {
	command   seam.SendCommand
	entered   chan seam.OpaqueID
	stop      chan func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)
	release   chan struct{}
	decisions atomic.Int32
}

func (*pendingWorkPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (p *pendingWorkPermit) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	return p.command, nil, nil
}
func (*pendingWorkPermit) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	return nil, errors.New("controlled work path was not selected")
}
func (p *pendingWorkPermit) BeginWorkDispatchWithStop(_ context.Context, _ seam.SendCommand, accepted seam.Accepted, stop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error)) (*seam.Accepted, error) {
	p.entered <- accepted.OperationID
	p.stop <- stop
	<-p.release
	return nil, &seam.WorkAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: errors.New("synthetic entered admission failure")}
}
func (p *pendingWorkPermit) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	p.decisions.Add(1)
	return nil, nil, errors.New("unsettled admission was recorded as refusal")
}

func TestSendWorkEnteredFailureRetainsExactCancellation(t *testing.T) {
	ctx := context.Background()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := &pendingWorkTestStore{newFakeStore()}
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 5, ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "synthetic-model", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	adapter := &fakeAdapter{}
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
		return choice, seam.UsageBindingMetadata{BillingLaneID: "payer"}, nil
	}})
	t.Cleanup(a.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &choice.RouteModelIntent
	cmd.Origin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: "origin", OriginOperationID: "parent"}}
	permit := &pendingWorkPermit{command: cmd, entered: make(chan seam.OpaqueID, 1), stop: make(chan func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error), 1), release: make(chan struct{})}
	sink := &fakeSink{}
	type result struct {
		value seam.WorkSendResult
		err   error
	}
	finished := make(chan result, 1)
	go func() { value, err := a.SendWork(ctx, permit, sink); finished <- result{value, err} }()
	var operation seam.OpaqueID
	select {
	case operation = <-permit.entered:
	case <-time.After(5 * time.Second):
		close(permit.release)
		t.Fatal("SendWork did not reach the controlled admission")
	}
	stop := <-permit.stop
	if outcome, err := stop(ctx, seam.WorkStopParent); err != nil || outcome != seam.CancelledBeforeStart {
		t.Fatalf("exact operation was not flagged before dispatch: %s %v", outcome, err)
	}
	close(permit.release)
	got := <-finished
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(got.err, &pending) || pending.OperationID != operation || got.value.Accepted.OperationID != "" || permit.decisions.Load() != 0 || adapter.callCount() != 0 {
		t.Fatalf("entered failure was misreported: %+v %v decisions=%d provider_calls=%d", got.value, got.err, permit.decisions.Load(), adapter.callCount())
	}
	accepted, _, results, errs := sink.snapshot()
	if len(accepted) != 0 || len(results) != 0 || len(errs) != 0 {
		t.Fatalf("unsettled admission emitted ordinary events: accepted=%d results=%d errors=%d", len(accepted), len(results), len(errs))
	}
}
