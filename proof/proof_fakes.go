package message

import (
	"context"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakeStore is the minimal seam.MessageStore double: one conversation table,
// guarded by its own mutex since the dispatch worker and the test goroutine
// both touch it.
type fakeStore struct {
	mu                  sync.Mutex
	conversations       map[seam.OpaqueID]seam.Conversation
	completedResults    []seam.Result
	completedReceipts   []seam.Receipt
	recordedReceipts    []seam.Receipt
	partialResults      []seam.Result
	partialReceipts     []seam.Receipt
	forceCommitConflict bool
	// commitPartialErr, when set, is CommitPartial's storage failure.
	commitPartialErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{conversations: make(map[seam.OpaqueID]seam.Conversation)}
}

func (s *fakeStore) seed(c seam.Conversation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conversations[c.ConversationID] = c
}

func (s *fakeStore) LoadTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conversations[conversationID]
	if !ok {
		return seam.Transcript{}, fmt.Errorf("fakeStore: unknown conversation %s", conversationID)
	}
	return seam.Transcript{Conversation: c, Entries: proofHistory()}, nil
}

func (s *fakeStore) EnsureStandingMain(ctx context.Context) (seam.Conversation, error) {
	return seam.Conversation{}, nil
}

func (s *fakeStore) CommitCompleted(ctx context.Context, res seam.Result, rec seam.Receipt, input seam.Content) (seam.Commit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.forceCommitConflict {
		return seam.Commit{}, seam.TypedError{Code: seam.CodeCommitConflict, Message: "forced conflict for test"}
	}
	c := s.conversations[res.ConversationID]
	c.HeadID = seam.NewOpaqueID()
	c.Generation = res.ConversationGeneration + 1
	s.conversations[res.ConversationID] = c
	s.completedResults = append(s.completedResults, res)
	s.completedReceipts = append(s.completedReceipts, rec)
	return seam.Commit{HeadID: c.HeadID, Generation: c.Generation}, nil
}

func (s *fakeStore) CommitPartial(ctx context.Context, res seam.Result, rec seam.Receipt, input seam.Content) (seam.Commit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commitPartialErr != nil {
		return seam.Commit{}, s.commitPartialErr
	}
	c := s.conversations[res.ConversationID]
	c.HeadID = seam.NewOpaqueID()
	c.Generation = res.ConversationGeneration + 1
	s.conversations[res.ConversationID] = c
	s.partialResults = append(s.partialResults, res)
	s.partialReceipts = append(s.partialReceipts, rec)
	return seam.Commit{HeadID: c.HeadID, Generation: c.Generation}, nil
}

func (s *fakeStore) RecordReceipt(ctx context.Context, rec seam.Receipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordedReceipts = append(s.recordedReceipts, rec)
	return nil
}

// fakeHandle is the minimal seam.CredentialHandle double.
type fakeHandle struct {
	ref seam.CredentialReferenceID
	gen int64
}

func (h fakeHandle) ReferenceID() seam.CredentialReferenceID { return h.ref }
func (h fakeHandle) Generation() int64                       { return h.gen }
func (h fakeHandle) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }

// fakeResolver is the minimal seam.CredentialResolver double.
type fakeResolver struct {
	ref     seam.CredentialReferenceID
	failErr error
}

func (r *fakeResolver) Reference() seam.CredentialReferenceID { return r.ref }
func (r *fakeResolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	if r.failErr != nil {
		return nil, r.failErr
	}
	return fakeHandle{ref: r.ref, gen: 1}, nil
}

// fakeClassifier is the minimal seam.OutcomeClassifier double: it maps the
// evidence outcome to one stable code, exactly as a real classifier would for
// this narrow evidence shape, so tests can assert on that code without
// re-implementing the classifier's own decision table.
type fakeClassifier struct{}

func (fakeClassifier) Classify(ctx context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	switch ev.Outcome {
	case seam.OutcomeCancelled:
		return seam.TypedError{
			Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "operation cancelled",
			UnderlyingCause: seam.UnderlyingCause{Source: "fakeClassifier", Type: "cancelled"},
		}
	case seam.OutcomeInterrupted:
		return seam.TypedError{
			Code: seam.CodeStreamTerminalLost, Phase: seam.PhaseStream, Retryability: seam.RetryExplicitPolicyOnly,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
			Message:         "stream ended without a terminal event",
			UnderlyingCause: seam.UnderlyingCause{Source: "fakeClassifier", Type: "terminal_lost"},
		}
	default:
		return seam.TypedError{
			Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetryCauseDependent,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUnspecified,
			Message:         "provider rejected",
			UnderlyingCause: seam.UnderlyingCause{Source: "fakeClassifier", Type: "provider_rejected"},
		}
	}
}

// fakeAdapter is the minimal seam.ProviderAdapter double. started/release let
// a test hold a dispatch open deterministically (no sleep loops) to exercise
// admission-queue-full and cancel-before-start.
type fakeAdapter struct {
	bindingID seam.OpaqueID

	mu    sync.Mutex
	calls int

	started   chan struct{}
	startOnce sync.Once
	release   chan struct{}

	behavior func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error)
}

func (f *fakeAdapter) BindingID() seam.OpaqueID { return f.bindingID }

func (f *fakeAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()

	if f.started != nil {
		f.startOnce.Do(func() { close(f.started) })
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
	}
	return f.behavior(ctx, req, sink)
}

func (f *fakeAdapter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeSink is the minimal Sink double: it records every record in order,
// guarded by its own mutex since Emit/Result/Error can be called from the
// single dispatch worker while a test goroutine reads the recorded slices.
type fakeSink struct {
	mu       sync.Mutex
	accepted []seam.Accepted
	stream   []seam.StreamEvent
	results  []seam.Result
	errors   []seam.ErrorEvent
}

func (s *fakeSink) Accepted(ev seam.Accepted) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accepted = append(s.accepted, ev)
	return nil
}

func (s *fakeSink) Emit(ev seam.StreamEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stream = append(s.stream, ev)
	return nil
}

func (s *fakeSink) Result(ev seam.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, ev)
	return nil
}

func (s *fakeSink) Error(ev seam.ErrorEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errors = append(s.errors, ev)
	return nil
}

func (s *fakeSink) snapshot() ([]seam.Accepted, []seam.StreamEvent, []seam.Result, []seam.ErrorEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.Accepted{}, s.accepted...),
		append([]seam.StreamEvent{}, s.stream...),
		append([]seam.Result{}, s.results...),
		append([]seam.ErrorEvent{}, s.errors...)
}

const testBindingID = seam.OpaqueID("mb-q06-anthropic-001")

func testBinding() seam.BindingCoordinate {
	return seam.BindingCoordinate{
		ModelBindingID:  testBindingID,
		AccountID:       "acct-q06-anthropic-001",
		RouteInstanceID: "route-q06-anthropic-messages-001",
		RouteTypeID:     "rt-anthropic-subscription-messages",
		RouteGeneration: 1,
		VendorModelID:   "claude-test-model",
		ExecutionMode:   seam.ExecutionModeOrdinary,
	}
}

// newTestCommand builds a valid gormlin.message.send.v1 command against a
// conversation seeded at head/gen exactly matching it, so a test opts into
// staleness explicitly rather than by accident.
func newTestCommand(conversationID, headID seam.OpaqueID, gen int) seam.SendCommand {
	return seam.SendCommand{
		Envelope:                       seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID:                      seam.NewOpaqueID(),
		StandingAgentID:                seam.StandingAgentID,
		ConversationID:                 conversationID,
		ConversationHeadID:             headID,
		ExpectedConversationGeneration: gen,
		MessageID:                      seam.NewOpaqueID(),
		MessageGeneration:              seam.FirstMessageGeneration,
		ModelBindingID:                 testBindingID,
		ExecutionMode:                  seam.ExecutionModeOrdinary,
		Input:                          seam.TextContent("hello"),
		Stream:                         true,
	}
}
