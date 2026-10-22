package conversation

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Protect optional adoption from a legacy pending attempt: a late event-write
// failure rolls back the messages/head/new receipt and keeps the attempt pending.
func TestCompletedAdoptionIsAtomicForLegacyPendingAttempt(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "adoption.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(l, nil)
	c, err := store.EnsureStandingMain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.SendCommand{CommandID: "original-command", ConversationID: c.ConversationID, ConversationHeadID: c.HeadID, ExpectedConversationGeneration: c.Generation, MessageID: "original-user", Input: seam.TextContent("remember original request")}
	session := seam.ProviderSession{ProviderSessionID: "provider-thread", ProviderTurnID: "provider-turn"}
	decision := seam.ContinuationDecision{CredentialSource: "exact-profile", SourceHead: c.HeadID}
	authority := seam.AttemptAuthority{OperationID: "original-op", ReceiptID: "original-receipt"}
	if err := store.BeginProviderAttempt(ctx, seam.ProviderAttempt{OperationID: authority.OperationID, Command: cmd, Authority: authority, Decision: decision, Session: session}); err != nil {
		t.Fatal(err)
	}
	completedAt := time.Now().Unix()
	observation := seam.RecoveryObservation{ThreadID: session.ProviderSessionID, TurnID: session.ProviderTurnID, TipTurnID: session.ProviderTurnID, State: "completed", ThreadStatus: "idle", Qualified: true, CredentialSource: "exact-profile", CompletedAt: &completedAt}
	view := seam.RecoveryAttemptView{AttemptOperationID: authority.OperationID, ObservationID: "preview-observation", ObservedAt: time.Now().UTC(), Qualified: true}
	if err := store.SaveRecoveryObservation(ctx, c, authority.OperationID, observation, view); err != nil {
		t.Fatal(err)
	}
	response := seam.TextContent("recovered answer")
	snapshot := seam.RecoveryPreviewSnapshot{SnapshotID: "snapshot", AttemptOperationID: authority.OperationID, ConversationID: c.ConversationID, HeadID: c.HeadID, Generation: c.Generation, ObservationID: view.ObservationID, Digest: "digest", Recovered: seam.RecoveredProviderResponse{Complete: true, Response: &response, Observation: observation}}
	if err := store.SaveRecoveryPreview(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	request := seam.RecoveryAdoptRequest{RecoveryContinueRequest: seam.RecoveryContinueRequest{CommandID: "adoption-command", ConversationID: c.ConversationID, ExpectedHeadID: c.HeadID, ExpectedGeneration: c.Generation, AttemptOperationID: authority.OperationID, ObservationID: view.ObservationID}, SnapshotID: snapshot.SnapshotID}
	receipt := seam.Receipt{Envelope: seam.Envelope{OperationID: "adoption-op"}, ReceiptID: "adoption-receipt", CommandID: request.CommandID, Outcome: seam.OutcomeCompleted, ProviderSession: &session, Continuation: &decision}
	adoption := seam.RecoveryAdoptionCommit{EventID: view.ObservationID, Request: request, Snapshot: snapshot, Attempt: seam.SavedProviderAttempt{OperationID: authority.OperationID, Command: &cmd, Authority: &authority, AcceptedHead: c.HeadID}, View: view, Receipt: receipt}
	unchanged := adoptionRows(t, l)
	for _, coordinate := range []string{"head", "generation"} {
		stale := adoption
		if coordinate == "head" {
			stale.Request.ExpectedHeadID = "old-head"
		} else {
			stale.Request.ExpectedGeneration--
		}
		if _, err := store.AdoptCompletedAttempt(ctx, stale); err == nil || !strings.Contains(err.Error(), "original accepted conversation head") {
			t.Fatalf("stale %s was not refused at head guard: %v", coordinate, err)
		}
		if adoptionRows(t, l) != unchanged {
			t.Fatalf("stale %s changed durable adoption state", coordinate)
		}
	}
	// Duplicate existing event ID fails after the shared commit helper wrote
	// messages/head/receipt inside the still-open transaction.
	if _, err := store.AdoptCompletedAttempt(ctx, adoption); err == nil {
		t.Fatal("late event conflict unexpectedly committed")
	}
	if adoptionRows(t, l) != unchanged {
		t.Fatal("late failure changed messages, receipts, heads, operations, or recovery evidence")
	}
	transcript, err := store.LoadTranscript(ctx, c.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if transcript.Conversation.HeadID != c.HeadID || len(transcript.Entries) != 0 || len(transcript.Continuation.Pending) != 1 {
		t.Fatal("failed adoption changed the head, transcript, or pending attempt")
	}
	adoption.EventID = "adoption-event"
	reply, err := store.AdoptCompletedAttempt(ctx, adoption)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Generation != c.Generation+1 || reply.Outcome != "adopted_completed" {
		t.Fatalf("adoption result=%+v", reply)
	}
	transcript, err = store.LoadTranscript(ctx, c.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript.Entries) != 1 || transcript.Entries[0].Input.Blocks[0].Text != "remember original request" || transcript.Entries[0].Response.Blocks[0].Text != "recovered answer" {
		t.Fatal("adoption lost original input or recovered reply")
	}
	if len(transcript.Continuation.Pending) != 0 || transcript.Continuation.Receipt.ReceiptID != receipt.ReceiptID || transcript.Continuation.Receipt.ProviderSession.ProviderTurnID != session.ProviderTurnID {
		t.Fatal("new head does not point to its completed native receipt")
	}
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var attemptState string
	if err := tx.QueryRow(ctx, `SELECT state FROM provider_attempts WHERE operation_id=?`, string(authority.OperationID)).Scan(&attemptState); err != nil {
		t.Fatal(err)
	}
	if attemptState != "recovered_completed" {
		t.Fatalf("optional adoption did not atomically resolve the legacy attempt: %q", attemptState)
	}
	saved, err := store.LoadRecoveryAdoption(ctx, request.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	if saved == nil || saved.Request != request || saved.Reply.HeadID != reply.HeadID {
		t.Fatal("idempotent result lost exact original request or head")
	}
	// Exercise the actual authority retry boundary against the durable result.
	// No provider or classifier is configured: retries must never reach either.
	a := message.New(message.Config{Store: store})
	defer a.Close()
	unchanged = adoptionRows(t, l)
	retried, err := a.AdoptRecovery(ctx, request)
	if err != nil || !reflect.DeepEqual(retried, reply) {
		t.Fatalf("exact adoption retry did not return the original result: %+v, %v", retried, err)
	}
	reused := request
	reused.SnapshotID = "different-snapshot"
	if _, err := a.AdoptRecovery(ctx, reused); err == nil || !strings.Contains(err.Error(), "command identity was reused") {
		t.Fatalf("same command with changed snapshot was not refused: %v", err)
	}
	if adoptionRows(t, l) != unchanged {
		t.Fatal("idempotent retry or rejected snapshot reuse mutated durable state")
	}
	if _, err := store.AdoptCompletedAttempt(ctx, adoption); err == nil {
		t.Fatal("same attempt adopted twice")
	}
}

// Compare every persisted value touched by adoption, not just message counts.
func adoptionRows(t *testing.T, l *ledger.Ledger) string {
	t.Helper()
	ctx := context.Background()
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var snapshot []any
	for _, table := range []string{"messages", "receipts", "conversation_heads", "operations", "provider_attempts", "provider_recovery_events", "provider_recovery_previews"} {
		rows, err := tx.Query(ctx, "SELECT * FROM "+table+" ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, pointers := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			snapshot = append(snapshot, []any{table, values})
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
