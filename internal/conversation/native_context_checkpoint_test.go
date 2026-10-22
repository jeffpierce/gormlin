package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeContextCheckpointPinsCompletedReceiptAndObservedSession(t *testing.T) {
	ctx := context.Background()
	f := makeOrphanFixture(t, true)
	binding, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	binding.Coordinate.ExecutionMode = seam.ExecutionModeNativeAgent
	home, err := seam.NewCodexAccountHomeAffinity(binding.Coordinate.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	sourceSession := seam.ProviderSession{ProviderSessionID: "server-thread-1", ProviderTurnID: "turn-1"}
	cred := seam.CredentialReferenceID("credential-ref")
	credGeneration := int64(4)
	routeGeneration := binding.Coordinate.RouteGeneration
	receipt := seam.Receipt{Envelope: seam.Envelope{SchemaVersion: seam.SchemaReceipt, OperationID: f.accepted.OperationID, CreatedAt: now,
		Causal: seam.Causal{CommandID: f.command.CommandID, ConversationID: f.command.ConversationID, ConversationHeadID: f.command.ConversationHeadID, MessageID: f.command.MessageID}},
		ReceiptID: "completed-source-receipt", CommandID: f.command.CommandID, Outcome: seam.OutcomeCompleted,
		IntendedBinding: binding.Coordinate, ActualBinding: &binding.Coordinate, RouteGeneration: &routeGeneration,
		CredentialReferenceID: &cred, CredentialGeneration: &credGeneration, ProviderSession: &sourceSession,
		NativeHome: home, Continuation: &seam.ContinuationDecision{NativeHome: home, Mode: seam.ContinuationResume, CredentialSource: "selected-account",
			SourceHead: f.command.ConversationHeadID, SourceGeneration: f.command.ExpectedConversationGeneration, Session: &sourceSession}}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := json.Marshal(seam.TextContent("Retained synthetic input"))
	assistant, _ := json.Marshal(seam.TextContent("native source response"))
	committed, err := CommitCompleted(ctx, f.ledger, nil, CommitRequest{ConversationID: string(f.command.ConversationID), OperationID: string(f.accepted.OperationID), CommandID: string(f.command.CommandID),
		ExpectedGeneration: int64(f.command.ExpectedConversationGeneration), Receipt: receiptJSON, ReceiptID: string(receipt.ReceiptID), ConfigRevision: 1,
		UserMessage:      Message{MessageID: string(f.command.MessageID), OperationID: string(f.accepted.OperationID), ConversationID: string(f.command.ConversationID), Generation: 0, Role: "user", Content: user, CreatedAt: now},
		AssistantMessage: Message{MessageID: "assistant-source", OperationID: string(f.accepted.OperationID), ConversationID: string(f.command.ConversationID), Generation: 0, Role: "assistant", Content: assistant, CreatedAt: now}})
	if err != nil {
		t.Fatalf("commit source head: %v", err)
	}

	cmd := f.command
	cmd.CommandID, cmd.MessageID = "checkpoint-command", "checkpoint-message"
	cmd.ConversationHeadID, cmd.ExpectedConversationGeneration = seam.OpaqueID(committed.NewHead.HeadID), int(committed.NewHead.Generation)
	cmd.ModelBindingID, cmd.ExecutionMode = binding.Coordinate.ModelBindingID, seam.ExecutionModeNativeAgent
	currentBinding := binding.Coordinate
	currentBinding.RouteGeneration++ // live route refresh, same semantic account/route/model
	accepted := f.accepted
	accepted.OperationID, accepted.CommandID, accepted.MessageID = "checkpoint-operation", cmd.CommandID, cmd.MessageID
	accepted.ConversationHeadID, accepted.ExpectedConversationGeneration, accepted.SelectedBinding = cmd.ConversationHeadID, cmd.ExpectedConversationGeneration, currentBinding
	accepted.ProviderSnapshot = &seam.AcceptedProviderSnapshot{NativeHome: home, CredentialReferenceID: cred, CredentialGeneration: credGeneration + 1}
	if err := f.store.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatalf("accept checkpoint operation: %v", err)
	}
	target := seam.ContextCheckpointTarget{ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration, OperationID: accepted.OperationID}
	decision := seam.ContinuationDecision{NativeHome: home, Mode: seam.ContinuationResume, CredentialSource: "selected-account",
		SourceHead: target.HeadID, SourceGeneration: target.Generation, SourceReceipt: receipt.ReceiptID, Session: &sourceSession}
	intent := seam.NativeContextCompactionIntent{Target: target, Decision: decision, ReservedCheckpointID: "native-cp-1", CreatedAt: now.Add(time.Second)}
	// The provider's read-only thread qualification happens before BeforeIssue.
	// A local steering turn arriving in that interval is unrelated to the
	// remote source thread and must not prevent the durable intent or RPC.
	appendTestWorkingRevision(t, f.ledger, target.OperationID, 1, now.Add(1200*time.Millisecond))
	if err := f.store.BeginNativeContextCompaction(ctx, intent); err != nil {
		t.Fatalf("retain pre-RPC intent: %v", err)
	}
	if err := f.store.BeginNativeContextCompaction(ctx, intent); err == nil {
		t.Fatal("same accepted operation retained a second issue intent")
	}
	pending, err := f.store.LoadUnresolvedNativeContextCompaction(ctx, target, receipt.ReceiptID)
	if err != nil || pending == nil || pending.State != seam.NativeCompactionPending {
		t.Fatalf("pending intent did not survive read: record=%+v err=%v", pending, err)
	}
	// The host may also accept steering after the intent is retained while the
	// provider-owned compaction is in flight. Keep the original revision in the
	// intent, but do not lose a correlated effect because the local journal moved.
	appendTestWorkingRevision(t, f.ledger, target.OperationID, 2, now.Add(1500*time.Millisecond))
	currentTarget := target
	currentTarget.WorkingRevision = 2
	staleRead, err := f.store.LoadUnresolvedNativeContextCompaction(ctx, target, receipt.ReceiptID)
	if err != nil || staleRead == nil || staleRead.Intent.Target.WorkingRevision != target.WorkingRevision {
		t.Fatalf("stale snapshot did not retain unresolved intent provenance: record=%+v err=%v", staleRead, err)
	}
	observation := seam.NativeContextCompactionObservation{Session: seam.ProviderSession{ProviderSessionID: sourceSession.ProviderSessionID, ProviderTurnID: "turn-2"}, ItemID: "compaction-item-2", ObservedAt: now.Add(2 * time.Second)}
	confirmedCheckpoint, err := f.store.ConfirmNativeContextCompaction(ctx, target, decision, observation)
	if err != nil || confirmedCheckpoint == nil || confirmedCheckpoint.ID != intent.ReservedCheckpointID {
		t.Fatalf("atomic confirmation: checkpoint=%+v err=%v", confirmedCheckpoint, err)
	}
	cp := *confirmedCheckpoint
	confirmed, err := f.store.LoadUnresolvedNativeContextCompaction(ctx, target, receipt.ReceiptID)
	if err != nil || confirmed != nil {
		t.Fatalf("confirmed intent remained unresolved: record=%+v err=%v", confirmed, err)
	}
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, cp); err != nil {
		t.Fatalf("save native checkpoint: %v", err)
	}
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, cp); err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	loaded, err := f.store.LoadNativeContextCheckpoint(ctx, currentTarget, receipt.ReceiptID)
	if err != nil || loaded == nil || loaded.ID != cp.ID || loaded.Observation.Session.ProviderTurnID != "turn-2" {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}

	// A retry may be accepted against the same unchanged head after the creator
	// attempt interrupted. The retained checkpoint remains qualified by its
	// immutable creator and source receipt, not by the later operation ID.
	retryCommand := cmd
	retryCommand.CommandID, retryCommand.MessageID = "checkpoint-retry-command", "checkpoint-retry-message"
	retryAccepted := accepted
	retryAccepted.OperationID, retryAccepted.CommandID, retryAccepted.MessageID = "checkpoint-retry-operation", retryCommand.CommandID, retryCommand.MessageID
	settleTx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = settleTx.Exec(ctx, `UPDATE dispatch_intents SET active=0,state='interrupted',terminal_at=? WHERE operation_id=?`, now.Add(3*time.Second).Format(time.RFC3339Nano), target.OperationID); err != nil {
		settleTx.Rollback()
		t.Fatal(err)
	}
	if err = settleTx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.BeginDispatch(ctx, retryCommand, retryAccepted); err != nil {
		t.Fatalf("accept later operation on unchanged head: %v", err)
	}
	retryTarget := currentTarget
	retryTarget.OperationID = retryAccepted.OperationID
	retryTarget.WorkingRevision = 0
	loaded, err = f.store.LoadNativeContextCheckpoint(ctx, retryTarget, receipt.ReceiptID)
	if err != nil || loaded == nil || loaded.ID != cp.ID {
		t.Fatalf("later operation could not load creator checkpoint: loaded=%+v err=%v", loaded, err)
	}
	retryDecision := decision
	retryDecision.NativeContextCheckpointID = cp.ID
	retryDecision.Session = &cp.Observation.Session
	refused := seam.NativeContextCompactionIntent{Target: retryTarget, Decision: retryDecision, ReservedCheckpointID: "native-cp-refused", CreatedAt: now.Add(3 * time.Second)}
	if err := f.store.BeginNativeContextCompaction(ctx, refused); err != nil {
		t.Fatalf("retain refused operation intent: %v", err)
	}
	noEffect := seam.UnderlyingCause{Source: "provider.codex.compaction", Type: "rpc_refused", ProviderStatus: "rpc:-32601"}
	if err := f.store.ResolveNativeContextCompaction(ctx, retryTarget, seam.NativeCompactionRefused, &noEffect); err != nil {
		t.Fatalf("retain definitive refusal: %v", err)
	}
	if pending, err := f.store.LoadUnresolvedNativeContextCompaction(ctx, retryTarget, receipt.ReceiptID); err != nil || pending != nil {
		t.Fatalf("definitive refusal remained unresolved: record=%+v err=%v", pending, err)
	}

	unknownCommand := retryCommand
	unknownCommand.CommandID, unknownCommand.MessageID = "checkpoint-unknown-command", "checkpoint-unknown-message"
	unknownAccepted := retryAccepted
	unknownAccepted.OperationID, unknownAccepted.CommandID, unknownAccepted.MessageID = "checkpoint-unknown-operation", unknownCommand.CommandID, unknownCommand.MessageID
	settleRetry, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = settleRetry.Exec(ctx, `UPDATE dispatch_intents SET active=0,state='interrupted',terminal_at=? WHERE operation_id=?`, now.Add(4*time.Second).Format(time.RFC3339Nano), retryTarget.OperationID); err != nil {
		settleRetry.Rollback()
		t.Fatal(err)
	}
	if err = settleRetry.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.BeginDispatch(ctx, unknownCommand, unknownAccepted); err != nil {
		t.Fatalf("accept unknown-outcome follow-up: %v", err)
	}
	unknownTarget := retryTarget
	unknownTarget.OperationID = unknownAccepted.OperationID
	unknownDecision := retryDecision
	unknown := seam.NativeContextCompactionIntent{Target: unknownTarget, Decision: unknownDecision, ReservedCheckpointID: "native-cp-unknown", CreatedAt: now.Add(5 * time.Second)}
	if err := f.store.BeginNativeContextCompaction(ctx, unknown); err != nil {
		t.Fatalf("retain uncertain operation intent: %v", err)
	}
	uncertain := seam.UnderlyingCause{Source: "provider.codex.compaction", Type: "terminal_unobserved"}
	if err := f.store.ResolveNativeContextCompaction(ctx, unknownTarget, seam.NativeCompactionUnknown, &uncertain); err != nil {
		t.Fatalf("retain uncertain outcome: %v", err)
	}
	unknownRecord, err := f.store.LoadUnresolvedNativeContextCompaction(ctx, unknownTarget, receipt.ReceiptID)
	if err != nil || unknownRecord == nil || unknownRecord.State != seam.NativeCompactionUnknown || unknownRecord.Cause == nil {
		t.Fatalf("uncertain outcome lost its attribution: record=%+v err=%v", unknownRecord, err)
	}

	cp2 := cp
	cp2.ID, cp2.SourceSession = "native-cp-2", cp.Observation.Session
	cp2.Observation = seam.NativeContextCompactionObservation{Session: seam.ProviderSession{ProviderSessionID: sourceSession.ProviderSessionID, ProviderTurnID: "turn-3"}, ItemID: "compaction-item-3", ObservedAt: now.Add(3 * time.Second)}
	cp2.CreatedAt = now.Add(4 * time.Second)
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, cp2); err != nil {
		t.Fatalf("save repeated compaction: %v", err)
	}
	invalid := cp2
	invalid.ID, invalid.SourceSession = "native-cp-invalid-thread", cp2.Observation.Session
	invalid.SourceSession.ProviderSessionID = "unrelated-thread"
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, invalid); err == nil {
		t.Fatal("unrelated source thread was accepted")
	}

	invalid = cp2
	invalid.ID, invalid.SourceSession = "native-cp-invalid-home", cp2.Observation.Session
	invalid.Observation.Session.ProviderTurnID = "turn-4"
	invalid.Observation.ItemID, invalid.Observation.ObservedAt, invalid.CreatedAt = "compaction-item-4", now.Add(5*time.Second), now.Add(6*time.Second)
	updateAcceptedForCheckpoint(t, f.ledger, target.OperationID, func(a *seam.Accepted) {
		a.ProviderSnapshot.NativeHome, _ = seam.NewCodexAccountHomeAffinity("other-account")
	})
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, invalid); err == nil {
		t.Fatal("changed native home was accepted")
	}
	updateAcceptedForCheckpoint(t, f.ledger, target.OperationID, func(a *seam.Accepted) { a.SelectedBinding.AccountID = "other-account" })
	invalid.ID = "native-cp-invalid-account"
	if err := f.store.SaveNativeContextCheckpoint(ctx, currentTarget, invalid); err == nil {
		t.Fatal("changed native account was accepted")
	}
}

func appendTestWorkingRevision(t *testing.T, l *ledger.Ledger, operation seam.OpaqueID, sequence uint64, created time.Time) {
	t.Helper()
	content, _ := json.Marshal(seam.TextContent("steering accepted during compaction"))
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(context.Background(), `INSERT INTO live_control_working_turns(
		operation_id,sequence,role,content_json,source_usage_attempt_id,control_links_json,digest,created_at)
		VALUES(?,?,'user',?,'','[]','test-steering-digest',?)`, string(operation), sequence, string(content), created.Format(time.RFC3339Nano)); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func updateAcceptedForCheckpoint(t *testing.T, l *ledger.Ledger, operation seam.OpaqueID, change func(*seam.Accepted)) {
	t.Helper()
	ctx := context.Background()
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = tx.QueryRow(ctx, "SELECT accepted_json FROM dispatch_intents WHERE operation_id=?", string(operation)).Scan(&raw); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	var accepted seam.Accepted
	if err = json.Unmarshal([]byte(raw), &accepted); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	change(&accepted)
	updated, err := json.Marshal(accepted)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "UPDATE dispatch_intents SET accepted_json=? WHERE operation_id=?", string(updated), string(operation)); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func applyTestMigration(t *testing.T, l *ledger.Ledger, migration ledger.Migration) {
	t.Helper()
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range migration.SQL {
		if _, err = tx.Exec(context.Background(), statement); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
