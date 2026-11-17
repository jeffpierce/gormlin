package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOverflowCommitRetainsExactNativeSessionAfterReopen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	id := string(seam.NewOpaqueID())
	now := time.Now().UTC()
	if err := files.AppendFact(ctx, id, factRoot, ConversationRoot{StandingAgentID: "agent:prime:main", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, id, factHead, makeHead(id, "head-0", 0, "", now)); err != nil {
		t.Fatal(err)
	}
	op, command, message := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	home, _ := seam.NewCodexAccountHomeAffinity("account-1")
	binding := seam.BindingCoordinate{AccountID: "account-1", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", ExecutionMode: seam.ExecutionModeNativeAgent}
	failure := seam.NewContextOverflowError("codex.app-server", seam.ContextOverflow{Provider: "codex", ProviderCode: "contextWindowExceeded"}, "overflow")
	failure.UnderlyingCause.ProviderStatus = "turn/completed:failed"
	ref, generation := seam.CredentialReferenceID("credential-1"), int64(4)
	rec := seam.Receipt{Envelope: seam.Envelope{OperationID: op}, ReceiptID: "receipt-" + op, Outcome: seam.OutcomeFailed,
		ActualBinding: &binding, NativeHome: home, CredentialReferenceID: &ref, CredentialGeneration: &generation,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "failed-thread", ProviderTurnID: "failed-turn"}, Error: &failure,
		Continuation: &seam.ContinuationDecision{NativeHome: home, CredentialSource: "source-1"}}
	receipt, _ := json.Marshal(rec)
	result, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: op, Causal: seam.Causal{CommandID: command}},
		ConversationID: seam.OpaqueID(id), MessageID: message, StandingAgentID: "agent:prime:main", Outcome: seam.OutcomeFailed, ReceiptID: rec.ReceiptID, Error: &failure})
	content, _ := encodeContent(&seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "failed input remains"}}})
	req := CommitRequest{Outcome: string(seam.OutcomeFailed), ConversationID: id, OperationID: string(op), CommandID: string(command),
		UserMessage: Message{MessageID: string(message), Content: content}, AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: []byte("null")},
		Receipt: receipt, Result: result, ReceiptID: string(rec.ReceiptID), TranscriptFiles: files}
	committed, err := commitPairCore(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadTranscriptWithFiles(ctx, id, reopened)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Continuation.Receipt
	if !seam.NativeOverflowContinuation(got) || got.ReceiptID != rec.ReceiptID || got.OperationID != op || got.NativeHome != home ||
		*got.CredentialReferenceID != ref || *got.CredentialGeneration != generation || got.ProviderSession.ProviderTurnID != "failed-turn" {
		t.Fatalf("reopened continuation=%+v", got)
	}
	if _, found, err := completedHeadReceiptAt(ctx, id, "head-0", reopened); err != nil || found {
		t.Fatalf("overflow leaked to prior head: found=%v err=%v", found, err)
	}
	// Uncommitted facts cannot grant continuation even if they claim a generation.
	fact := nativeSessionFact{HeadID: "not-committed", Generation: 2, Session: *rec.ProviderSession}
	if err := appendNativeSession(ctx, reopened, id, &fact); err != nil {
		t.Fatal(err)
	}
	if _, found, err := completedHeadReceiptAt(ctx, id, "not-committed", reopened); err != nil || found {
		t.Fatalf("prepared fact granted continuation: found=%v err=%v", found, err)
	}
	// Any other failed or stopped native turn also leaves its thread at its
	// head: Codex keeps that turn in the thread and the next turn continues it.
	for _, outcome := range []seam.Outcome{seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeInterrupted} {
		rec.Error, rec.Outcome, req.Outcome = nil, outcome, string(outcome)
		req.Receipt, _ = json.Marshal(rec)
		if fact, err := completedNativeSession(req, committed.NewHead); err != nil || fact == nil ||
			fact.Session.ProviderSessionID != "failed-thread" || fact.Outcome != outcome {
			t.Fatalf("%s turn left no thread at its head: %+v %v", outcome, fact, err)
		}
	}
	t.Logf("reopened committed head=%s generation=%d operation=%s receipt=%s retained failed-thread/failed-turn; prior and uncommitted heads refused", committed.NewHead.HeadID, committed.NewHead.Generation, op, got.ReceiptID)
}
