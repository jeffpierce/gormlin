package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeLegacyReaderMergesFrozenStateAcrossDowngrade(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "native-lineage.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	standing, err := EnsureStandingMain(ctx, l, nil)
	if err != nil {
		t.Fatal(err)
	}
	home, err := seam.NewCodexNativeHomeAffinity("acct-lineage", "pin-lineage", 1)
	if err != nil {
		t.Fatal(err)
	}
	agentID := seam.OpaqueID(standing.StandingAgentID)
	rev1 := seam.AcceptedAgentDefinition{StandingAgentID: agentID, Revision: 1, Digest: "digest-one"}
	rev2 := seam.AcceptedAgentDefinition{StandingAgentID: agentID, Revision: 2, Digest: "digest-two"}
	rev3 := seam.AcceptedAgentDefinition{StandingAgentID: agentID, Revision: 3, Digest: "digest-three"}
	frozen := &seam.NativeStandingInstructionState{
		Format: seam.NativeStandingInstructionFormat,
		LegacyDefinitions: []seam.NativeAgentDefinitionRef{{
			Definition: rev1, ConfigRevision: seam.ConfigRevisionInt(10),
		}},
	}
	if err := insertNativeCommittedHead(ctx, l, standing.ConversationID, string(agentID), 1, "thread-other", home, rev2, nil, 10); err != nil {
		t.Fatal(err)
	}
	if err := insertNativeCommittedHead(ctx, l, standing.ConversationID, string(agentID), 2, "thread-main", home, rev2, frozen, 11); err != nil {
		t.Fatal(err)
	}
	if err := insertNativeCommittedHead(ctx, l, standing.ConversationID, string(agentID), 3, "thread-main", home, rev3, nil, 12); err != nil {
		t.Fatal(err)
	}

	snapshot, err := readContinuation(ctx, mustReadTx(t, l), standing.ConversationID, "head-3")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.LegacyInstructionError != "" {
		t.Fatalf("unexpected attribution error: %s", snapshot.LegacyInstructionError)
	}
	if len(snapshot.LegacyAgentDefinitions) != 2 {
		t.Fatalf("legacy refs=%d, want 2", len(snapshot.LegacyAgentDefinitions))
	}
	got := snapshot.LegacyAgentDefinitions[0]
	if got.Definition != rev1 || got.ConfigRevision.String() != "10" {
		t.Fatalf("legacy ref=%+v, want rev1 at config 10", got)
	}
	later := snapshot.LegacyAgentDefinitions[1]
	if later.Definition != rev3 || later.ConfigRevision.String() != "12" {
		t.Fatalf("later unlabelled ref=%+v, want rev3 at config 12", later)
	}
}

func mustReadTx(t *testing.T, l *ledger.Ledger) *ledger.ReadTx {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Close() })
	return tx
}

func insertNativeCommittedHead(ctx context.Context, l *ledger.Ledger, conversationID, agentID string, generation int64, thread string, home seam.NativeHomeAffinity, definition seam.AcceptedAgentDefinition, state *seam.NativeStandingInstructionState, configRevision int64) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	userID := fmt.Sprintf("user-%d", generation)
	assistantID := fmt.Sprintf("assistant-%d", generation)
	headID := fmt.Sprintf("head-%d", generation)
	operationID := fmt.Sprintf("operation-%d", generation)
	receiptID := fmt.Sprintf("receipt-%d", generation)
	userJSON, _ := json.Marshal(seam.TextContent("input"))
	assistantJSON, _ := json.Marshal(seam.TextContent("response"))
	for _, row := range []struct {
		id, role string
		body     []byte
	}{{userID, "user", userJSON}, {assistantID, "assistant", assistantJSON}} {
		if _, err := tx.Exec(ctx, "INSERT INTO messages(message_id, conversation_id, generation, role, content_json, created_at) VALUES(?,?,?,?,?,?)", row.id, conversationID, generation, row.role, string(row.body), now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "INSERT INTO conversation_heads(conversation_id, head_id, generation, committed_at, message_id) VALUES(?,?,?,?,?)", conversationID, headID, generation, now, assistantID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO operations(operation_id, command_id, conversation_id, message_id, state, accepted_at, terminal_at, config_revision) VALUES(?,?,?,?,?,?,?,?)", operationID, "command-"+fmt.Sprint(generation), conversationID, assistantID, "completed", now, now, configRevision); err != nil {
		return err
	}
	var accepted *seam.AcceptedAgentDefinition
	if definition != (seam.AcceptedAgentDefinition{}) {
		accepted = &definition
	}
	receipt := seam.Receipt{
		AgentDefinition: accepted,
		NativeHome:      home,
		Envelope: seam.Envelope{
			OperationID:    seam.OpaqueID(operationID),
			ConfigRevision: seam.ConfigRevisionInt(configRevision),
			Causal:         seam.Causal{ConversationID: seam.OpaqueID(conversationID)},
		},
		ReceiptID:       seam.OpaqueID(receiptID),
		Outcome:         seam.OutcomeCompleted,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: thread, StandingInstructions: state},
	}
	raw, _ := json.Marshal(receipt)
	if _, err := tx.Exec(ctx, "INSERT INTO receipts(receipt_id, operation_id, receipt_json, outcome, created_at) VALUES(?,?,?,?,?)", receiptID, operationID, string(raw), "completed", now); err != nil {
		return err
	}
	return tx.Commit()
}
