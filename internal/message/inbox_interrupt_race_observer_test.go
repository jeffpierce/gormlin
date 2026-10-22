package message

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Only the response timing is controlled: the real SQLite inbox commit has
// completed before the message authority receives SubmitInbox's return.
type inboxCommitPausedStore struct {
	*conversation.Store
	committed chan struct{}
	returned  chan struct{}
	calls     atomic.Int32
}

func (s *inboxCommitPausedStore) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	item, err := s.Store.SubmitInbox(ctx, cmd)
	if err != nil {
		return item, err
	}
	if s.calls.Add(1) > 1 {
		return item, nil
	}
	close(s.committed)
	select {
	case <-s.returned:
		return item, nil
	case <-ctx.Done():
		return item, ctx.Err()
	}
}

func TestInboxObserverInterruptCannotCancelSuccessorAfterCommit(t *testing.T) {
	firstEntered, firstRelease := make(chan struct{}), make(chan struct{})
	secondEntered := make(chan context.Context, 1)
	secondRelease := make(chan struct{})
	var calls atomic.Int32
	var originalOp, successorOp seam.OpaqueID
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			originalOp = req.Command.OperationID
			close(firstEntered)
			select {
			case <-firstRelease:
			case <-ctx.Done():
				return seam.DispatchOutcome{}, ctx.Err()
			}
		} else {
			successorOp = req.Command.OperationID
			secondEntered <- ctx
			select {
			case <-secondRelease:
			case <-ctx.Done():
				return seam.DispatchOutcome{}, ctx.Err()
			}
		}
		return inboxObserverComplete(), inboxObserverText(sink, "completed actual operation")
	})
	f.a.Close()
	store := &inboxCommitPausedStore{Store: f.store, committed: make(chan struct{}), returned: make(chan struct{})}
	cfg := f.config
	cfg.Store = store
	f.a = New(cfg)
	t.Cleanup(f.a.Close)
	f.start(t)
	awaitInboxSignal(t, firstEntered)
	// Current host activation knows this owner while its original turn runs.
	// The original terminal callback can therefore find the committed input.
	f.a.ResumeInbox(f.coord)
	submitCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := f.a.SubmitInbox(submitCtx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "racing-interrupt", Mode: "interrupt", Content: seam.TextContent("run this pending correction")})
		finished <- err
	}()
	awaitInboxSignal(t, store.committed)
	close(firstRelease)
	var successorContext context.Context
	select {
	case successorContext = <-secondEntered:
	case <-submitCtx.Done():
		t.Fatal("observation context ended before successor")
	case <-time.After(5 * time.Second):
		t.Fatal("actual committed input did not start its next turn")
	}
	close(store.returned)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interrupt did not return after committed store reply")
	}
	if successorContext.Err() != nil || originalOp == successorOp {
		t.Fatalf("late interrupt cancelled a different operation: original=%s successor=%s cause=%v", originalOp, successorOp, successorContext.Err())
	}
	replayed, err := f.a.SubmitInbox(submitCtx, seam.InboxSubmit{AttachmentCoordinate: f.coord, ItemID: "racing-interrupt", Mode: "interrupt", Content: seam.TextContent("run this pending correction")})
	if err != nil || replayed.InterruptOperationID != originalOp || successorContext.Err() != nil {
		t.Fatalf("idempotent interrupt retry retargeted successor: %+v cause=%v %v", replayed, successorContext.Err(), err)
	}
	close(secondRelease)
	waitTerminal(t, f.done)
	waitTerminal(t, f.done)
	items, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil || len(items) != 1 || items[0].State != "delivered" || items[0].OperationID != successorOp || calls.Load() != 2 {
		t.Fatalf("committed interrupt input was lost or replayed: %+v calls=%d %v", items, calls.Load(), err)
	}
	t.Logf("original_operation=%s successor_operation=%s inbox_commit_before_original_terminal=true successor_started_before_submit_return=true interrupt_target=original_only idempotent_retry_target=original_only successor_cancelled=false input_delivery=once provider_dispatches=2 external_provider_calls=0", originalOp, successorOp)
}

func TestSendNowInterruptCapturesPendingBatchAndReplayCannotCancelSuccessor(t *testing.T) {
	firstEntered := make(chan struct{})
	secondEntered := make(chan context.Context, 1)
	secondRelease := make(chan struct{})
	var calls atomic.Int32
	var originalOp, successorOp seam.OpaqueID
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			originalOp = req.Command.OperationID
			close(firstEntered)
			<-ctx.Done()
			return seam.DispatchOutcome{}, ctx.Err()
		}
		successorOp = req.Command.OperationID
		secondEntered <- ctx
		select {
		case <-secondRelease:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
		return inboxObserverComplete(), inboxObserverText(sink, "successor completed")
	})
	f.start(t)
	awaitInboxSignal(t, firstEntered)
	if _, err := f.a.SubmitInbox(context.Background(), seam.InboxSubmit{
		AttachmentCoordinate: f.coord, ItemID: "send-now-pending", Mode: "accumulate",
		Content: seam.TextContent("deliver this pending message now"),
	}); err != nil {
		t.Fatal(err)
	}
	staleCoord := f.coord
	staleCoord.AttachmentRevision++
	if _, err := f.a.StopConversation(context.Background(), staleCoord, seam.InboxStopIntentInterrupt); err != nil {
		t.Fatal(err)
	}
	var successorContext context.Context
	select {
	case successorContext = <-secondEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("captured pending batch did not start its next turn")
	}
	items, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil || len(items) != 1 || items[0].InterruptOperationID != originalOp || items[0].OperationID != successorOp {
		t.Fatalf("pending batch lost its exact interrupt target: %+v err=%v", items, err)
	}
	if outcome, err := f.a.StopConversation(context.Background(), staleCoord, seam.InboxStopIntentInterrupt); err != nil || outcome != seam.CancelNotFound {
		t.Fatalf("replayed Send-now retargeted successor: outcome=%s err=%v", outcome, err)
	}
	if successorContext.Err() != nil {
		t.Fatalf("Send-now replay cancelled replacement operation: %v", successorContext.Err())
	}
	close(secondRelease)
	waitTerminal(t, f.done)
	waitTerminal(t, f.done)
	if calls.Load() != 2 {
		t.Fatalf("send-now caused %d provider dispatches, want exactly two", calls.Load())
	}
	t.Logf("original_operation=%s successor_operation=%s matched_pending_items=1 target_persisted=true replay_cancelled_successor=false provider_dispatches=2", originalOp, successorOp)
}

func TestPlainStopCancelsRunningOperationWithoutPendingInboxItems(t *testing.T) {
	entered := make(chan struct{})
	var calls atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		return seam.DispatchOutcome{}, ctx.Err()
	})
	f.start(t)
	awaitInboxSignal(t, entered)
	if outcome, err := f.a.StopConversation(context.Background(), f.coord, seam.InboxStopIntentStop); err != nil || outcome != seam.CancelEffectUncertain {
		t.Fatalf("plain Stop did not cancel an empty running turn: outcome=%s err=%v", outcome, err)
	}
	waitTerminal(t, f.done)
	if calls.Load() != 1 {
		t.Fatalf("plain Stop dispatched %d provider turns, want 1", calls.Load())
	}
	t.Log("plain_stop_intent=stop pending_inbox_items=0 exact_running_operation_cancelled=true replacement_dispatch=false")
}
