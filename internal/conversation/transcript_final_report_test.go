package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCompletedTranscriptHydratesReportReferenceFromRetainedResult(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("accepted question")
	cmd, _ := f.begin(t, "report-op", "report-command", "report-user", input)
	turns := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: input},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("final report")},
	}}
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope,
		StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID,
		MessageGeneration: cmd.MessageGeneration, Outcome: seam.OutcomeCompleted, Response: ptrReportContent(seam.TextContent("final report")),
		ConversationHeadID: cmd.ConversationHeadID, ConversationGeneration: cmd.ExpectedConversationGeneration,
		ReceiptID: "report-receipt", WorkingTurns: turns,
		FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: uint64ptr(1)}}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID,
		Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	transcript, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil || len(transcript.Entries) != 1 {
		t.Fatalf("transcript entries=%d err=%v", len(transcript.Entries), err)
	}
	ref := transcript.Entries[0].FinalAssistantReport
	if ref == nil || ref.Kind != seam.AssistantReportWorkingTurn || ref.WorkingTurnSequence == nil || *ref.WorkingTurnSequence != 1 {
		t.Fatalf("hydrated final report=%+v, want retained sequence 1", ref)
	}
}

func uint64ptr(value uint64) *uint64 { return &value }

func ptrReportContent(content seam.Content) *seam.Content { return &content }
