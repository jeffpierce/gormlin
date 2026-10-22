package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFileBackedCommittedResultFrameReemitsCanonicalPayload(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range TranscriptFileMigration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.EnableTranscriptFiles(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	input := seam.TextContent("accepted input")
	cmd, stamp := f.begin(t, "file-result-op", "file-result-command", "file-result-message", input)
	response := seam.TextContent("canonical completed response")
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID, CreatedAt: stamp},
		StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID,
		MessageGeneration: cmd.MessageGeneration, Outcome: seam.OutcomeCompleted, Response: &response,
		ConversationHeadID: cmd.ConversationHeadID, ConversationGeneration: cmd.ExpectedConversationGeneration,
		ReceiptID: "file-result-receipt"}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: result.Outcome}
	commit, err := f.store.CommitCompleted(ctx, result, receipt, input)
	if err != nil {
		t.Fatal(err)
	}
	result.ConversationHeadID = commit.HeadID
	result.ConversationGeneration = commit.Generation
	fullPayload, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var storedPayload string
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = read.QueryRow(ctx, `SELECT payload_json FROM conversation_frames WHERE operation_id=? AND event_key='result'`, string(cmd.OperationID)).Scan(&storedPayload)
	_ = read.Close()
	if err != nil || strings.Contains(storedPayload, "canonical completed response") {
		t.Fatalf("SQL retained a competing full result body: %s / %v", storedPayload, err)
	}

	replayed, err := f.store.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: cmd.OperationID, SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: fullPayload, CreatedAt: stamp})
	if err != nil {
		t.Fatalf("same committed result frame was not idempotent: %v", err)
	}
	if replayed.FrameID == "" || replayed.ConversationSequence <= 0 || string(replayed.Payload) != string(fullPayload) {
		t.Fatalf("frame replay did not return canonical body and original coordinates: %+v", replayed)
	}
	changed := result
	changed.Response = &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "different result"}}}
	changedPayload, _ := json.Marshal(changed)
	if _, err = f.store.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: cmd.OperationID, SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: changedPayload, CreatedAt: stamp}); err == nil {
		t.Fatal("changed content reused the committed result frame identity")
	}

	page, err := f.store.ReadFrames(ctx, f.attachment, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	found, resultCount := false, 0
	for _, frame := range page.Frames {
		if frame.EventKey == "result" {
			resultCount++
			var hydrated seam.Result
			if err := json.Unmarshal(frame.Payload, &hydrated); err != nil || hydrated.Response == nil || hydrated.Response.Blocks[0].Text != response.Blocks[0].Text {
				t.Fatalf("hydrated result = %+v, %v", hydrated.Response, err)
			}
			if frame.FrameID != replayed.FrameID || frame.ConversationSequence != replayed.ConversationSequence {
				t.Fatal("result replay duplicated or changed the durable frame coordinates")
			}
			found = true
		}
	}
	if !found || resultCount != 1 {
		t.Fatalf("frame page result count = %d; want one canonical result", resultCount)
	}
	transcript, err := f.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil || len(transcript.Entries) != 1 || transcript.Entries[0].Response.Blocks[0].Text != response.Blocks[0].Text {
		t.Fatalf("transcript hydration = %+v, %v", transcript.Entries, err)
	}
}
