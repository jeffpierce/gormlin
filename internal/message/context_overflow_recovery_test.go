package message

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The recovery contract across the seam: an adapter's ERR-CONTEXT-OVERFLOW
// makes the authority compact once below the stated limit, retry once, and
// record the durable chat notice (read back through a reopened store, as
// after a reload); with nothing to summarize it fails by name without a
// second provider request. Production store, journal and usage accounting;
// only the provider is controlled.
func TestContextOverflowCompactsOnceAndRetriesOnce(t *testing.T) {
	limit, requested := int64(8000), int64(9100)
	overflow := func(sink seam.StreamSink) (seam.DispatchOutcome, error) {
		typed := provider.ContextOverflowError("openai.http", "OpenAI", "claude-test-model",
			seam.ContextOverflow{Provider: "openai", ProviderCode: "context_length_exceeded", LimitTokens: &limit, RequestedTokens: &requested})
		_ = sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageFailed, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageFailed, Failure: &typed}, typed
	}
	var mu sync.Mutex
	var calls []string
	reply := func(sink seam.StreamSink, call, text string) (seam.DispatchOutcome, error) {
		calls = append(calls, call)
		if err := inboxObserverText(sink, text); err != nil {
			return seam.DispatchOutcome{}, err
		}
		return inboxObserverComplete(), nil
	}
	conversationCalls := 0
	f := newInboxObserver(t, tools.NewRegistry(), func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		defer mu.Unlock()
		if req.Purpose == "context_compaction" {
			return reply(sink, "summary", strings.Repeat("Earlier the user shared a long note and got an acknowledgement. ", 12))
		}
		if conversationCalls++; conversationCalls == 1 {
			return reply(sink, "turn1", strings.Repeat("acknowledged and considered ", 900))
		} else if conversationCalls == 2 {
			calls = append(calls, "turn2-overflow")
			return overflow(sink)
		}
		return reply(sink, "turn2-retry", "retried answer")
	})
	first := overflowSend(t, f, strings.Repeat("a long note about the garden plan ", 900), f.conversation.HeadID, f.conversation.Generation)
	if first.Outcome != seam.OutcomeCompleted {
		t.Fatalf("first turn: %+v", first.Error)
	}
	second := overflowSend(t, f, "what next?", first.ConversationHeadID, first.ConversationGeneration)
	if second.Outcome != seam.OutcomeCompleted || second.Response == nil || !strings.Contains(second.Response.Blocks[len(second.Response.Blocks)-1].Text, "retried answer") {
		t.Fatalf("recovered turn: outcome=%s error=%+v calls=%v", second.Outcome, second.Error, calls)
	}
	if got := strings.Join(calls, ","); !strings.HasPrefix(got, "turn1,turn2-overflow,summary") || !strings.HasSuffix(got, "summary,turn2-retry") {
		t.Fatalf("provider calls = %s", got)
	}
	notices := overflowNotices(t, f)
	if len(notices) != 1 || notices[0].Code != noticeCompactedToFit || notices[0].AnchorOperationID == "" ||
		!strings.HasPrefix(notices[0].Message, "Conversation compacted to fit claude-test-model's limit.") ||
		!strings.Contains(notices[0].Message, "limit 8,000 tokens") || !strings.HasSuffix(notices[0].Message, "retried once.") {
		t.Fatalf("notices = %+v", notices)
	}

	// A first turn has nothing earlier to summarize: one provider request, a
	// named ERR-CONTEXT-OVERFLOW, and no notice.
	attempts := 0
	g := newInboxObserver(t, tools.NewRegistry(), func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		return overflow(sink)
	})
	failed := overflowSend(t, g, "too long on its own", g.conversation.HeadID, g.conversation.Generation)
	if failed.Outcome != seam.OutcomeFailed || failed.Error == nil || failed.Error.Code != seam.CodeContextOverflow ||
		failed.Error.UnderlyingCause.Reason != "no_earlier_context" || !strings.Contains(failed.Error.Message, "limit 8,000 tokens") || attempts != 1 {
		t.Fatalf("unrecoverable overflow: attempts=%d result=%+v", attempts, failed.Error)
	}

	// Stop during the recovery's summary request ends the turn as cancelled;
	// the retry is never sent.
	summaryStarted, conversationCalls, calls := make(chan seam.OpaqueID, 1), 0, nil
	h := newInboxObserver(t, tools.NewRegistry(), func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if req.Purpose == "context_compaction" {
			summaryStarted <- req.Command.OperationID
			<-ctx.Done()
			return seam.DispatchOutcome{}, ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		if conversationCalls++; conversationCalls == 1 {
			return reply(sink, "turn1", strings.Repeat("acknowledged and considered ", 900))
		} else if conversationCalls == 2 {
			return overflow(sink)
		}
		return reply(sink, "unexpected-retry", "retried after stop")
	})
	first = overflowSend(t, h, strings.Repeat("a long note about the garden plan ", 900), h.conversation.HeadID, h.conversation.Generation)
	go func() {
		operation := <-summaryStarted
		if outcome, err := h.a.Cancel(context.Background(), operation); err != nil || outcome != seam.CancelEffectUncertain {
			t.Errorf("cancel during compaction: %s %v", outcome, err)
		}
	}()
	stopped := overflowSend(t, h, "what next?", first.ConversationHeadID, first.ConversationGeneration)
	if stopped.Outcome != seam.OutcomeCancelled || conversationCalls != 2 {
		t.Fatalf("stop during compaction: outcome=%s calls=%d error=%+v", stopped.Outcome, conversationCalls, stopped.Error)
	}
}

func overflowSend(t *testing.T, f *inboxObserverFixture, input string, head seam.OpaqueID, generation int) seam.Result {
	t.Helper()
	sink := &fakeSink{}
	cmd := newTestCommand(f.conversation.ConversationID, head, generation)
	cmd.Input = seam.TextContent(input)
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.coord}
	if accepted, err := f.a.Send(context.Background(), cmd, sink); err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("send: %+v %v", accepted, err)
	}
	select {
	case <-f.done:
	case <-time.After(10 * time.Second):
		t.Fatal("operation did not finish")
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.results[len(sink.results)-1]
}

// overflowNotices reads the durable notices through a new store instance on
// the same ledger, which is what a reloaded page lists.
func overflowNotices(t *testing.T, f *inboxObserverFixture) []seam.ConversationNotice {
	t.Helper()
	notices, err := conversation.NewStore(f.ledger, nil).ListConversationNotices(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	return notices
}
