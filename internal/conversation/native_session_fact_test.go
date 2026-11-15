package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// After the ledger deletion the completed native turn's session was written
// nowhere: every Codex turn started a fresh thread importing the saved history
// ("native thread not resumed" on every turn, Codex's own thread and
// compaction lost) and native tool refresh was always unavailable. A completed
// native commit must leave its session at the head it committed, and only
// there.
func TestCompletedNativeTurnLeavesItsSessionAtItsHead(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, now := string(seam.NewOpaqueID()), time.Now().UTC()
	if err := files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: "agent:prime:main", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, id, factHead, makeHead(id, "head-0", 0, "", now)); err != nil {
		t.Fatal(err)
	}
	commit := func(generation int64, mode seam.ExecutionMode, session *seam.ProviderSession) Head {
		op := seam.NewOpaqueID()
		commandID, messageID := seam.NewOpaqueID(), seam.NewOpaqueID()
		response := seam.TextContent("hi")
		binding := seam.BindingCoordinate{AccountID: "account-1", ExecutionMode: mode}
		receipt, _ := json.Marshal(seam.Receipt{Envelope: seam.Envelope{OperationID: op}, ReceiptID: "receipt-" + op, Outcome: seam.OutcomeCompleted,
			ActualBinding: &binding, ProviderSession: session, Continuation: &seam.ContinuationDecision{Mode: seam.ContinuationEmpty, CredentialSource: "source-1"}})
		result, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op, Causal: seam.Causal{CommandID: commandID}}, ConversationID: seam.OpaqueID(id),
			MessageID: messageID, Response: &response,
			StandingAgentID: "agent:prime:main", Outcome: seam.OutcomeCompleted, ReceiptID: "receipt-" + op, ActualBinding: &binding})
		content, _ := encodeContent(&seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hi"}}})
		got, err := commitPairCore(ctx, CommitRequest{ConversationID: id, OperationID: string(op), CommandID: string(commandID),
			ExpectedGeneration: generation, UserMessage: Message{MessageID: string(messageID), Content: content},
			AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: content},
			Receipt:          receipt, Result: result, ReceiptID: "receipt-" + string(op), TranscriptFiles: files})
		if err != nil {
			t.Fatal(err)
		}
		return got.NewHead
	}

	head := commit(0, seam.ExecutionModeNativeAgent, &seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"})
	native, found, err := completedHeadReceiptAt(ctx, id, head.HeadID, files)
	if err != nil || !found || native.Session.ProviderSessionID != "thread-1" || native.Session.ProviderTurnID != "turn-1" {
		t.Fatalf("native session at head %s = %+v found=%v err=%v", head.HeadID, native, found, err)
	}
	loaded, err := loadTranscriptWithFiles(ctx, id, files)
	if err != nil || loaded.Continuation == nil || loaded.Continuation.Receipt == nil ||
		loaded.Continuation.Receipt.ProviderSession.ProviderSessionID != "thread-1" || string(loaded.Continuation.Receipt.ReceiptID) != native.ReceiptID {
		t.Fatalf("continuation of head %s = %+v err=%v", head.HeadID, loaded.Continuation, err)
	}

	// A later head committed by another route has no native session; the
	// earlier thread must not be resumed past it.
	next := commit(head.Generation, seam.ExecutionModeOrdinary, &seam.ProviderSession{ProviderSessionID: "request-2"})
	if _, found, err := completedHeadReceiptAt(ctx, id, next.HeadID, files); err != nil || found {
		t.Fatalf("head %s of another route found=%v err=%v", next.HeadID, found, err)
	}
}
