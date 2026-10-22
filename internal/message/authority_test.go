package message

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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

func newTestAuthority(t *testing.T, store *fakeStore, adapter *fakeAdapter, resolver *fakeResolver, onTerminal func(seam.OpaqueID)) *Authority {
	t.Helper()
	a := New(Config{
		Adapters:       map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter},
		Resolvers:      map[seam.OpaqueID]seam.CredentialResolver{testBindingID: resolver},
		Catalog:        Catalog{testBindingID: testBinding()},
		Store:          store,
		Classifier:     fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("test-revision-1"),
		OnTerminal:     onTerminal,
	})
	t.Cleanup(a.Close)
	return a
}

func waitTerminal(t *testing.T, ch <-chan seam.OpaqueID) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for terminal receipt")
	}
}

// TestSendAcceptStreamCommit proves the completed path end to end: accept,
// stream sequence 0..n, terminal exactly once, commit.
func TestSendAcceptStreamCommit(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})

	adapter := &fakeAdapter{bindingID: testBindingID}
	adapter.behavior = func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		for i := int64(0); i < 3; i++ {
			if err := sink.Emit(seam.StreamEvent{Sequence: i, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID}); err != nil {
				return seam.DispatchOutcome{}, err
			}
		}
		if err := sink.Emit(seam.StreamEvent{Sequence: 3, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}

	resolver := &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}
	done := make(chan seam.OpaqueID, 1)
	a := newTestAuthority(t, store, adapter, resolver, func(id seam.OpaqueID) { done <- id })

	cmd := newTestCommand(conversationID, headID, 1)
	sink := &fakeSink{}
	accepted, err := a.Send(context.Background(), cmd, sink)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("accepted.State = %v, want accepted", accepted.State)
	}
	waitTerminal(t, done)

	_, stream, results, errs := sink.snapshot()
	if len(stream) != 4 {
		t.Fatalf("stream events = %d, want 4", len(stream))
	}
	for i, ev := range stream {
		if ev.Sequence != int64(i) {
			t.Fatalf("stream[%d].Sequence = %d, want %d", i, ev.Sequence, i)
		}
		if ev.OperationID != accepted.OperationID {
			t.Fatalf("stream[%d].OperationID not stamped to the operation", i)
		}
	}
	terminalCount := 0
	for _, ev := range stream {
		if ev.Terminal {
			terminalCount++
		}
	}
	if terminalCount != 1 {
		t.Fatalf("terminal stream events = %d, want exactly 1", terminalCount)
	}
	if len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted {
		t.Fatalf("results = %+v, want one completed result", results)
	}
	if results[0].ActualBinding == nil || results[0].ActualBinding.ModelBindingID != testBindingID {
		t.Fatalf("result.ActualBinding = %+v, want %s", results[0].ActualBinding, testBindingID)
	}
	if len(errs) != 0 {
		t.Fatalf("errors = %+v, want none for a completed outcome", errs)
	}
	if len(store.completedReceipts) != 1 || store.completedReceipts[0].Outcome != seam.OutcomeCompleted {
		t.Fatalf("completed receipts = %+v, want one completed", store.completedReceipts)
	}

	t.Logf("PASS accept->stream->commit: accepted=%s stream_events=%d result_outcome=%s committed_head=%s",
		accepted.OperationID, len(stream), results[0].Outcome, store.completedReceipts[0].ActualBinding.ModelBindingID)
}

// Caller observations never fence a fresh send; the accepted job and provider
// history use the host's current durable coordinates.
func TestSendStaleObservationUsesCurrentHead(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 5, StandingAgentID: seam.StandingAgentID})

	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if req.Command.ConversationHeadID != headID || req.Command.ExpectedConversationGeneration != 5 ||
			req.History.Conversation.HeadID != headID || req.History.Conversation.Generation != 5 {
			t.Errorf("dispatch did not use current head: command=%+v history=%+v", req.Command, req.History.Conversation)
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	resolver := &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}
	done := make(chan seam.OpaqueID, 1)
	a := newTestAuthority(t, store, adapter, resolver, func(id seam.OpaqueID) { done <- id })

	// ExpectedConversationGeneration=1 while the store holds generation 5:
	// a caller working from a stale read.
	cmd := newTestCommand(conversationID, "old-caller-head", 1)
	sink := &fakeSink{}
	accepted, err := a.Send(context.Background(), cmd, sink)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.ConversationHeadID != headID || accepted.ExpectedConversationGeneration != 5 || accepted.Causal.ConversationHeadID != headID {
		t.Fatalf("acceptance did not resolve the current head: %+v", accepted)
	}
	waitTerminal(t, done)
	_, _, results, errs := sink.snapshot()
	if len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted {
		t.Fatalf("results = %+v, want one completion", results)
	}
	if len(errs) != 0 {
		t.Fatalf("errors = %+v, want none", errs)
	}
	if got := adapter.callCount(); got != 1 {
		t.Fatalf("adapter called %d times, want 1", got)
	}

	t.Logf("caller_head=%s caller_generation=%d accepted_head=%s accepted_generation=%d adapter_calls=%d", cmd.ConversationHeadID, cmd.ExpectedConversationGeneration, accepted.ConversationHeadID, accepted.ExpectedConversationGeneration, adapter.callCount())
}

// TestSendBacklogHasNoCommandCeiling holds provider effects open while more
// than eight sends are accepted and dispatched under the same conversation.
func TestSendBacklogHasNoCommandCeiling(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})

	adapter := &fakeAdapter{
		bindingID: testBindingID,
		started:   make(chan struct{}),
		release:   make(chan struct{}),
		behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
		},
	}
	resolver := &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}
	a := newTestAuthority(t, store, adapter, resolver, nil)

	// job1: admitted, picked up by the FIFO scheduler, and blocked in Dispatch
	// while later accepted work continues to start.
	sink1 := &fakeSink{}
	if _, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), sink1); err != nil {
		t.Fatalf("Send job1: %v", err)
	}
	select {
	case <-adapter.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job1 dispatch to start")
	}

	const additional = 16
	for i := 0; i < additional; i++ {
		accepted, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), &fakeSink{})
		if err != nil {
			t.Fatalf("Send backlog item %d: %v", i, err)
		}
		if accepted.State != seam.AcceptanceAccepted {
			t.Fatalf("backlog item %d refused: %+v", i, accepted.Error)
		}
	}
	deadline := time.After(5 * time.Second)
	for adapter.callCount() < additional+1 {
		select {
		case <-deadline:
			t.Fatalf("only %d provider calls started for %d accepted operations", adapter.callCount(), additional+1)
		case <-time.After(time.Millisecond):
		}
	}
	snapshot, err := a.Diagnostic(context.Background())
	if err != nil {
		t.Fatalf("diagnostic while provider calls are blocked: %v", err)
	}
	depth := snapshot.QueueDepths[seam.LaneCommand]
	if depth.Bound != 0 {
		t.Fatalf("command queue still reports a ceiling: %+v", depth)
	}
	t.Logf("accepted_and_dispatched=%d command_queue_depth=%d bound=%d", adapter.callCount(), depth.Depth, depth.Bound)
	close(adapter.release)
}
