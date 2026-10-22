package message

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestInboxObserverTurnEndStartsFreshOperation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var firstOp, nextOp seam.OpaqueID
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			firstOp = req.Command.OperationID
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return seam.DispatchOutcome{}, ctx.Err()
			}
		} else {
			nextOp = req.Command.OperationID
			if firstOp == nextOp {
				t.Error("pending turn reused the original operation")
			}
			if len(req.Command.Input.Blocks) != 2 || req.Command.Input.Blocks[0].Text != "first pending" || req.Command.Input.Blocks[1].Text != "second pending" {
				t.Errorf("wrong next turn input: %+v", req.Command.Input)
			}
			if len(req.History.Entries) != 1 {
				t.Error("next turn did not load the newly committed head")
			}
		}
		if err := inboxObserverText(sink, "controlled reply"); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return inboxObserverComplete(), nil
	})
	f.start(t)
	awaitInboxSignal(t, entered)
	f.submit(t, "next-1", seam.TextContent("first pending"), false)
	f.submit(t, "next-2", seam.TextContent("second pending"), false)
	close(release)
	waitTerminal(t, f.done)
	waitTerminal(t, f.done)
	items, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.State != "delivered" || item.OperationID != nextOp || item.Boundary != "next_turn" {
			t.Errorf("next turn delivery: %+v", item)
		}
	}
	transcript, err := f.store.LoadTranscript(context.Background(), f.coord.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript.Entries) != 2 {
		t.Fatalf("durable turns=%d", len(transcript.Entries))
	}
	saved := transcript.Entries[1].InboxItems
	if len(saved) != 2 || saved[0].ItemID != "next-1" || saved[1].ItemID != "next-2" || saved[0].State != "delivered" || saved[0].OperationID != nextOp {
		t.Fatalf("persisted next-turn source array differs: %+v", saved)
	}
	t.Logf("original_operation=%s next_operation=%s provider_dispatches=%d input_items=%d durable_turns=%d", firstOp, nextOp, calls.Load(), len(items), len(transcript.Entries))
}

func TestInboxObserverInterruptCommitsPartialThenPending(t *testing.T) {
	entered := make(chan struct{})
	var calls atomic.Int32
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			if err := inboxObserverText(sink, "partial work already completed"); err != nil {
				return seam.DispatchOutcome{}, err
			}
			close(entered)
			<-ctx.Done()
			return seam.DispatchOutcome{}, ctx.Err()
		}
		if len(req.History.Entries) != 1 || req.History.Entries[0].Response == nil {
			t.Error("interrupted partial not offered to next model turn")
		}
		if req.Command.Input.Blocks[0].Text != "change direction" {
			t.Error("interrupt correction missing")
		}
		return inboxObserverComplete(), inboxObserverText(sink, "followed correction")
	})
	f.start(t)
	awaitInboxSignal(t, entered)
	f.submit(t, "interrupt-1", seam.TextContent("change direction"), true)
	waitTerminal(t, f.done)
	waitTerminal(t, f.done)
	transcript, err := f.store.LoadTranscript(context.Background(), f.coord.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript.Entries) != 2 || transcript.Entries[0].Outcome != seam.OutcomeCancelled {
		t.Fatalf("partial cancellation not retained: %+v", transcript.Entries)
	}
	if text := contentTextForObserver(transcript.Entries[0].Response); text == "" {
		t.Error("partial reply lost")
	}
	t.Logf("conversation=%s old_outcome=%s partial_preserved=true next_turn_items=1 provider_dispatches=%d", f.coord.ConversationID, transcript.Entries[0].Outcome, calls.Load())
}

func contentTextForObserver(content *seam.Content) string {
	if content == nil {
		return ""
	}
	var text string
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			text += block.Text
		}
	}
	return text
}

func TestInboxObserverNoticeHistoryCoalescesAndResolves(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	f := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		close(entered)
		<-release
		return inboxObserverComplete(), nil
	})
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	notice := seam.ConversationNotice{Code: string(seam.CodeConversationBusy), Message: "conversation is busy; retry after it finishes", AnchorOperationID: accepted.OperationID}
	for _, event := range []seam.OpaqueID{"notice-event-1", "notice-event-2", "notice-event-2"} {
		if _, err := f.store.RecordConversationNotice(context.Background(), f.coord, notice, event); err != nil {
			t.Fatal(err)
		}
	}
	before, err := f.store.ListConversationNotices(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || before[0].Historical || len(before[0].Occurrences) != 2 {
		t.Fatalf("notice stack not coalesced: %+v", before)
	}
	close(release)
	waitTerminal(t, f.done)
	// A new store instance reads the same durable evidence, as after reload.
	reopened := conversation.NewStore(f.ledger, nil)
	after, err := reopened.ListConversationNotices(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || !after[0].Historical || len(after[0].Occurrences) != 2 {
		t.Fatalf("cleared condition still current or history lost: %+v", after)
	}
	t.Logf("conversation=%s condition_rows=%d occurrence_events=%d replay_duplicate_added=false historical_after_terminal=%v retained_anchor=%s", f.coord.ConversationID, len(after), len(after[0].Occurrences), after[0].Historical, after[0].AnchorOperationID)
}
