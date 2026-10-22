package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTranscriptProjectsExactDispatchAcceptanceTime(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("accepted at the original boundary")
	cmd, acceptedAt := f.begin(t, "accepted-time-op", "accepted-time-command", "accepted-time-message", input)
	response := seam.TextContent("finished")
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response, ConversationHeadID: cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "accepted-time-receipt"}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	transcript, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil || len(transcript.Entries) != 1 {
		t.Fatalf("transcript entries=%d err=%v", len(transcript.Entries), err)
	}
	entry := transcript.Entries[0]
	if entry.AcceptedAt == nil || !entry.AcceptedAt.Equal(acceptedAt) {
		t.Fatalf("accepted_at=%v, want exact dispatch acceptance %s", entry.AcceptedAt, acceptedAt.Format(time.RFC3339Nano))
	}
	if entry.CreatedAt.Equal(acceptedAt) {
		t.Fatal("CreatedAt was repurposed as acceptance time; it must retain transcript commit meaning")
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var storedAccepted, storedTerminal string
	if err := read.QueryRow(ctx, `SELECT accepted_at,terminal_at FROM operations WHERE operation_id=?`, cmd.OperationID).Scan(&storedAccepted, &storedTerminal); err != nil {
		t.Fatal(err)
	}
	storedAcceptedAt, err := time.Parse(time.RFC3339Nano, storedAccepted)
	if err != nil || !storedAcceptedAt.Equal(acceptedAt) {
		t.Fatalf("operations.accepted_at=%q, want dispatch acceptance %s (parse error %v)", storedAccepted, acceptedAt.Format(time.RFC3339Nano), err)
	}
	storedTerminalAt, err := time.Parse(time.RFC3339Nano, storedTerminal)
	if err != nil || !storedTerminalAt.After(storedAcceptedAt) {
		t.Fatalf("operations.terminal_at=%q, want actual later terminal time (parse error %v)", storedTerminal, err)
	}
}
