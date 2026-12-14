package message

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestPartialCommitStorageFailureShowsCause: the provider stopped after it
// streamed, and saving the partial reply failed on transcript I/O. The error
// the chat shows carries that storage cause in underlying_cause.message (what
// frontend/src/shell/typedFailureDetails.ts renders), after the provider's
// own cause, and the recorded receipt carries the same error.
func TestPartialCommitStorageFailureShowsCause(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	const storageCause = "read conversations/c1.jsonl: The process cannot access the file because another process has locked a portion of the file."
	store.commitPartialErr = fmt.Errorf("conversation: look up result: %w", errors.New(storageCause))

	adapter := &fakeAdapter{bindingID: testBindingID}
	adapter.behavior = func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		_ = sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID})
		return seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "provider", RedactionStatus: "redacted"}}}, nil
	}
	done := make(chan seam.OpaqueID, 1)
	a := newTestAuthority(t, store, adapter, &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}, func(id seam.OpaqueID) { done <- id })
	sink := &fakeSink{}
	if _, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), sink); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitTerminal(t, done)

	_, _, results, errs := sink.snapshot()
	if len(errs) != 1 || len(results) != 1 {
		t.Fatalf("errors = %+v, results = %+v; want one of each", errs, results)
	}
	shown := errs[0].Error.UnderlyingCause
	want := "conversation: look up result: " + storageCause
	if !strings.Contains(shown.Message, want) {
		t.Fatalf("shown underlying_cause.message = %q; want it to contain the storage cause %q", shown.Message, want)
	}
	if shown.Source != "fakeClassifier" || shown.Type != "terminal_lost" {
		t.Fatalf("shown cause source/type = %q/%q; want the provider's fakeClassifier/terminal_lost", shown.Source, shown.Type)
	}
	if results[0].PartialCommitted || results[0].Error == nil || !strings.Contains(results[0].Error.UnderlyingCause.Message, want) {
		t.Fatalf("result = partial_committed:%v error:%+v; want not committed, with the storage cause", results[0].PartialCommitted, results[0].Error)
	}
	store.mu.Lock()
	receipts := append([]seam.Receipt(nil), store.recordedReceipts...)
	store.mu.Unlock()
	if len(receipts) != 1 || receipts[0].Error == nil || !strings.Contains(receipts[0].Error.UnderlyingCause.Message, want) {
		t.Fatalf("recorded receipts = %+v; want one carrying the storage cause", receipts)
	}
	t.Logf("shown error: code=%s message=%q underlying_cause.message=%q cause_chain=%q",
		errs[0].Error.Code, errs[0].Error.Message, shown.Message, shown.CauseChain)
}

// TestNotePartialCommitFailureKeepsProviderCause: a provider cause stays first,
// and one too long to leave room is cut so the storage cause stays inside the
// 1024 bytes the chat shows.
func TestNotePartialCommitFailureKeepsProviderCause(t *testing.T) {
	storage := errors.New("read head: disk full")
	for _, provider := range []string{"provider stream reset", strings.Repeat("é", 700)} {
		typed := seam.TypedError{UnderlyingCause: seam.UnderlyingCause{Message: provider}}
		notePartialCommitFailure(&typed, storage)
		got := typed.UnderlyingCause.Message
		kept := strings.TrimSuffix(got, "; partial work not saved: read head: disk full")
		if kept == got || !strings.HasPrefix(provider, kept) || kept == "" || len(got) > maxShownCauseBytes || !utf8.ValidString(got) {
			t.Fatalf("provider %d bytes: shown = %d bytes %q", len(provider), len(got), got)
		}
	}
}
