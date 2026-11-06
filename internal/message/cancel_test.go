package message

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCancelDoesNotTargetRememberedCompletedOperation(t *testing.T) {
	now := time.Now().UTC()
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{}, lastObserved: &seam.OperationSummary{
		OperationID: "completed-operation", TerminalAt: &now,
	}}
	outcome, err := a.Cancel(context.Background(), "completed-operation")
	if err != nil || outcome != seam.CancelNotFound {
		t.Fatalf("Cancel(completed operation) = %v, %v; want not_found", outcome, err)
	}
}

// TestCancelBeforeStart proves a cancel that lands while its target is still
// queued produces cancelled_before_start and the target's terminal event
// never sees a dispatch.
func TestCancelBeforeStart(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})

	blocker := &fakeAdapter{
		bindingID: testBindingID,
		started:   make(chan struct{}),
		release:   make(chan struct{}),
		behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
		},
	}
	resolver := &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}
	done := make(chan seam.OpaqueID, 2)
	a := newTestAuthority(t, store, blocker, resolver, func(id seam.OpaqueID) { done <- id })

	// job1 starts a blocked provider call while later operations remain live.
	sink1 := &fakeSink{}
	if _, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), sink1); err != nil {
		t.Fatalf("Send job1: %v", err)
	}
	select {
	case <-blocker.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job1 dispatch to start")
	}

	// job2 is cancelled from inside its own Accepted callback: Send has not
	// returned, so the job is not yet released to dispatch (its ready gate
	// closes when Send returns) and cannot have started. Cancelling after Send
	// returns races the dispatch loop, which runs admitted jobs concurrently,
	// so that ordering sees effect_unobserved whenever the machine is loaded.
	sink2 := &cancelOnAcceptSink{fakeSink: &fakeSink{}}
	sink2.cancel = func(id seam.OpaqueID) (seam.CancelOutcome, error) { return a.Cancel(context.Background(), id) }
	accepted2, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), sink2)
	if err != nil {
		t.Fatalf("Send job2: %v", err)
	}
	if accepted2.State != seam.AcceptanceAccepted {
		t.Fatalf("job2 accepted.State = %v, want accepted", accepted2.State)
	}
	outcome, err := sink2.outcome, sink2.cancelErr
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if outcome != seam.CancelledBeforeStart {
		t.Fatalf("Cancel outcome = %v, want cancelled_before_start", outcome)
	}

	close(blocker.release) // let job1 finish, then job2 runs and self-cancels
	waitTerminal(t, done)
	waitTerminal(t, done)

	_, _, results2, errs2 := sink2.snapshot()
	if len(results2) != 1 || results2[0].Outcome != seam.OutcomeCancelled {
		t.Fatalf("job2 results = %+v, want one cancelled", results2)
	}
	if results2[0].ActualBinding != nil {
		t.Fatalf("job2 result.ActualBinding = %+v, want nil: dispatch never began", results2[0].ActualBinding)
	}
	if len(errs2) != 1 || errs2[0].Error.Code != seam.CodeCancelled {
		t.Fatalf("job2 errors = %+v, want one ERR-CANCELLED", errs2)
	}
	if blocker.callCount() != 1 {
		t.Fatalf("adapter called %d times, want exactly 1 (job1 only)", blocker.callCount())
	}

	t.Logf("PASS cancel before start: outcome=%s job2_error=%s adapter_calls=%d",
		outcome, errs2[0].Error.Code, blocker.callCount())
}

// TestAdapterTerminalLost proves a dispatch that returns without ever framing
// a terminal event produces an uncertain receipt with actual_binding set
// (dispatch began) rather than a silently-assumed success.
func TestAdapterTerminalLost(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})

	adapter := &fakeAdapter{bindingID: testBindingID}
	adapter.behavior = func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		// Emits a non-terminal event and then returns as if the connection
		// dropped: no terminal event type, no error.
		_ = sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID})
		return seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "provider", RedactionStatus: "redacted"}}}, nil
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
	waitTerminal(t, done)

	_, _, results, errs := sink.snapshot()
	if len(results) != 1 || results[0].Outcome != seam.OutcomeInterrupted {
		t.Fatalf("results = %+v, want one uncertain", results)
	}
	if results[0].ActualBinding == nil || results[0].ActualBinding.ModelBindingID != testBindingID {
		t.Fatalf("result.ActualBinding = %+v, want set (dispatch began)", results[0].ActualBinding)
	}
	if len(errs) != 1 || errs[0].Error.Code != seam.CodeStreamTerminalLost {
		t.Fatalf("errors = %+v, want one ERR-STREAM-TERMINAL-LOST", errs)
	}
	if len(store.partialReceipts) != 1 {
		t.Fatalf("partial receipts = %d, want 1", len(store.partialReceipts))
	}
	rec := store.partialReceipts[0]
	if rec.Outcome != seam.OutcomeInterrupted || rec.ActualBinding == nil {
		t.Fatalf("receipt = %+v, want uncertain with actual_binding set", rec)
	}
	if len(store.completedReceipts) != 0 || len(store.partialResults) != 1 || !store.partialResults[0].PartialCommitted {
		t.Fatalf("completion/partial commit state = completed:%d partial:%+v; want one partial commit", len(store.completedReceipts), store.partialResults)
	}

	t.Logf("PASS adapter terminal-lost: accepted=%s result_outcome=%s error_code=%s receipt_actual_binding=%s",
		accepted.OperationID, results[0].Outcome, errs[0].Error.Code, rec.ActualBinding.ModelBindingID)
}

// cancelOnAcceptSink cancels its own operation when Accepted is delivered, the
// one point where the job is admitted but provably not yet released to dispatch.
type cancelOnAcceptSink struct {
	*fakeSink
	cancel    func(seam.OpaqueID) (seam.CancelOutcome, error)
	outcome   seam.CancelOutcome
	cancelErr error
}

func (s *cancelOnAcceptSink) Accepted(ev seam.Accepted) error {
	s.outcome, s.cancelErr = s.cancel(ev.OperationID)
	return s.fakeSink.Accepted(ev)
}
