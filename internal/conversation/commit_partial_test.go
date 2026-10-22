package conversation_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPartialCommitRetainsOutcomeAndAdvancesTranscript(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "partial.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	standing, err := conversation.EnsureStandingMain(ctx, l, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := conversation.NewStore(l, nil)
	conversationID := seam.OpaqueID(standing.ConversationID)
	operationID, commandID, messageID := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	envelope := seam.Envelope{OperationID: operationID, Causal: seam.Causal{
		ConversationID: conversationID, CommandID: commandID, MessageID: messageID,
	}}
	result := seam.Result{Envelope: envelope, StandingAgentID: seam.StandingAgentID,
		ConversationID: conversationID, MessageID: messageID, MessageGeneration: 1,
		Outcome: seam.OutcomeUncertain, ConversationHeadID: seam.OpaqueID(standing.HeadID),
		ConversationGeneration: int(standing.Generation), Response: &seam.Content{Blocks: []seam.ContentBlock{
			{Type: seam.ContentBlockText, Text: "retained partial answer"},
		}}}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: seam.NewOpaqueID(), CommandID: commandID,
		Outcome: seam.OutcomeUncertain}
	commit, err := store.CommitPartial(ctx, result, receipt, seam.TextContent("accepted question"))
	if err != nil {
		t.Fatal(err)
	}
	transcript, err := store.LoadTranscript(ctx, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	if commit.Generation != int(standing.Generation+1) || len(transcript.Entries) != 1 {
		t.Fatalf("head/transcript = generation %d, entries %d; want one advanced pair", commit.Generation, len(transcript.Entries))
	}
	entry := transcript.Entries[0]
	if entry.Input.Blocks[0].Text != "accepted question" || entry.Response == nil || entry.Response.Blocks[0].Text != "retained partial answer" {
		t.Fatalf("committed pair = %+v; want accepted input and retained partial answer", entry)
	}
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var operationState, receiptOutcome, receiptJSON string
	if err := tx.QueryRow(ctx, "SELECT state FROM operations WHERE operation_id=?", string(operationID)).Scan(&operationState); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, "SELECT outcome, receipt_json FROM receipts WHERE receipt_id=?", string(receipt.ReceiptID)).Scan(&receiptOutcome, &receiptJSON); err != nil {
		t.Fatal(err)
	}
	var savedReceipt seam.Receipt
	if err := json.Unmarshal([]byte(receiptJSON), &savedReceipt); err != nil {
		t.Fatal(err)
	}
	if operationState != "uncertain" || receiptOutcome != "uncertain" || savedReceipt.Outcome != seam.OutcomeUncertain {
		t.Fatalf("terminal outcome operation=%s receipt=%s body=%s; want uncertain", operationState, receiptOutcome, savedReceipt.Outcome)
	}
}
