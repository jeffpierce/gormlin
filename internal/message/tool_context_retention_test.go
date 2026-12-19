package message

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// watchedHistoryStore counts the histories it hands out that are still in memory.
type watchedHistoryStore struct {
	*fakeStore
	loads, held atomic.Int32
}

func (s *watchedHistoryStore) LoadTranscript(ctx context.Context, id seam.OpaqueID) (seam.Transcript, error) {
	transcript, err := s.fakeStore.LoadTranscript(ctx, id)
	// The turn copies entries but never their text, so watch the text.
	answer := strings.Repeat("an earlier answer ", 1<<12)
	s.loads.Add(1)
	s.held.Add(1)
	runtime.AddCleanup(unsafe.StringData(answer), func(held *atomic.Int32) { held.Add(-1) }, &s.held)
	response := seam.TextContent(answer)
	transcript.Entries = []seam.TranscriptEntry{{MessageID: seam.NewOpaqueID(), Outcome: seam.OutcomeCompleted,
		Input: seam.TextContent("an earlier message"), Response: &response}}
	return transcript, err
}

// A tool may keep its call's context after the turn: the browser host kept the
// one that closed each tab, and computer use keeps its last owner's. That must
// not keep the turn's loaded history. A long chat whose turns had closed tabs
// held about 500 MB of its own history until the app was restarted.
func TestAToolsContextDoesNotKeepTheEndedTurnsHistory(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := &watchedHistoryStore{fakeStore: newFakeStore()}
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	var kept context.Context
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "close_tab"}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		kept = ctx
		return "closed", nil
	})
	adapter := &fakeAdapter{bindingID: testBindingID}
	adapter.behavior = func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if len(req.History.Entries) == 0 {
			t.Error("the turn loaded no history, so this test shows nothing")
		}
		if result, err := req.HostTools.Execute(ctx, seam.ToolCall{ID: "call", Name: "close_tab", Arguments: json.RawMessage(`{}`)}); err != nil || result.IsError {
			t.Errorf("close_tab: %+v, %v", result, err)
		}
		err := sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
	}
	done := make(chan seam.OpaqueID, 1)
	a := New(Config{Adapters: map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credref-q06-anthropic-subscription-001"}},
		Catalog:   Catalog{testBindingID: testBinding()}, Store: store, Classifier: fakeClassifier{}, Tools: registry,
		ConfigRevision: seam.ConfigRevisionString("test-revision-1"), OnTerminal: func(id seam.OpaqueID) { done <- id }})
	t.Cleanup(a.Close)
	if _, err := a.Send(context.Background(), newTestCommand(conversationID, headID, 1), &fakeSink{}); err != nil {
		t.Fatal(err)
	}
	waitTerminal(t, done)
	if kept == nil {
		t.Fatal("the tool did not run")
	}
	for deadline := time.Now().Add(5 * time.Second); store.held.Load() > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of the ended turn's %d loaded histories are still held by the context its tool kept",
				store.held.Load(), store.loads.Load())
		}
		runtime.GC()
	}
	if tools.ExecutionContextFrom(kept).LatestHumanInput == nil {
		t.Fatal("the kept context lost its latest human message reader")
	}
}
