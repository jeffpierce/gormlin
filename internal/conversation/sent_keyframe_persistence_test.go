package conversation

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSentKeyframeSurvivesColdTranscriptReloadAsHostMetadata(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("accepted input stays exact")
	cmd, _ := f.begin(t, "frame-operation", "frame-command", "frame-message", input)
	frame := "[Gormlin harness keyframe] exact sent frame"
	appends := []seam.HostPromptAppend{{AfterSequence: 1, Text: "later host context"}}
	response := seam.TextContent("completed assistant response")
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope, SentKeyframe: &frame, HostPromptAppends: appends, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response, ConversationHeadID: cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "frame-receipt"}
	event, err := json.Marshal(result)
	if err != nil || strings.Contains(string(event), frame) {
		t.Fatalf("provider frame leaked through the public result DTO: %v", err)
	}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID,
		Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.Open(ctx, f.database, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, _, err := reopened.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(reopened, nil).LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 {
		t.Fatalf("cold transcript entries=%d", len(loaded.Entries))
	}
	entry := loaded.Entries[0]
	if entry.SentKeyframe == nil || *entry.SentKeyframe != frame || entry.Input.Blocks[0].Text != input.Blocks[0].Text {
		t.Fatalf("reloaded frame/input = %v / %q", entry.SentKeyframe, entry.Input.Blocks[0].Text)
	}
	if len(entry.HostPromptAppends) != 1 || entry.HostPromptAppends[0] != appends[0] {
		t.Fatalf("reloaded later host append = %+v", entry.HostPromptAppends)
	}
	projected := (seam.Transcript{Entries: []seam.TranscriptEntry{entry}}).WithRetainedSentKeyframes()
	blocks := projected.Entries[0].Input.Blocks
	if len(blocks) != 3 || !blocks[1].HostPromptMetadata || blocks[1].Text != "\n\n"+frame ||
		!blocks[2].HostPromptMetadata || blocks[2].Text != "later host context" {
		t.Fatal("reopened sent frame and later append did not project as hidden provider-only metadata")
	}
	if len(entry.Input.Blocks) != 1 || entry.Input.Blocks[0].Text != input.Blocks[0].Text {
		t.Fatal("provider projection changed durable accepted user input")
	}
	page, err := NewStore(reopened, nil).ReadFrames(ctx, f.attachment, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range page.Frames {
		if frame.EventKey == sentKeyframeEvent || frame.SchemaVersion == seam.SchemaHostPromptMetadata {
			t.Fatal("host-only metadata entered the attachment frame DTO")
		}
	}
	read, err := reopened.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var metadataSequence int64
	var deliveries int
	err = read.QueryRow(ctx, `SELECT conversation_sequence FROM conversation_frames WHERE operation_id=? AND event_key=?`,
		cmd.OperationID, sentKeyframeEvent).Scan(&metadataSequence)
	if err == nil {
		err = read.QueryRow(ctx, `SELECT count(*) FROM frame_deliveries WHERE frame_id=(SELECT frame_id FROM conversation_frames WHERE operation_id=? AND event_key=?)`,
			cmd.OperationID, sentKeyframeEvent).Scan(&deliveries)
	}
	_ = read.Close()
	if err != nil || deliveries != 0 || page.ThroughSequence != metadataSequence {
		t.Fatalf("host metadata delivery/cursor = deliveries:%d through:%d metadata:%d err:%v", deliveries, page.ThroughSequence, metadataSequence, err)
	}
}

func TestTranscriptFileAuthoritySurvivesColdReopenAndContinuesWriting(t *testing.T) {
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
	root := filepath.Join(t.TempDir(), "transcripts")
	if err := f.store.EnableTranscriptFiles(ctx, root); err != nil {
		t.Fatal(err)
	}

	input := seam.TextContent("first durable input")
	cmd, _ := f.begin(t, "file-op-1", "file-command-1", "file-message-1", input)
	response := seam.TextContent("first durable response")
	turns := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{Sequence: 1, Role: seam.WorkingTurnUser, Content: input}}}
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response, WorkingTurns: turns,
		ConversationHeadID: cmd.ConversationHeadID, ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "file-receipt-1"}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := ledger.Open(ctx, f.database, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := LoadTranscript(ctx, reopened, string(cmd.ConversationID)); err == nil || !strings.Contains(err.Error(), "were not opened in this run") {
		t.Fatalf("unconfigured cold reader did not fail closed: %v", err)
	}
	unconfiguredRead, err := reopened.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = readAcceptedOperationResultTx(ctx, unconfiguredRead, seam.Accepted{Envelope: seam.Envelope{OperationID: cmd.OperationID},
		ConversationID: cmd.ConversationID, ReceiptID: "file-receipt-1", MessageID: cmd.MessageID}, 0)
	_ = unconfiguredRead.Close()
	if err == nil || !strings.Contains(err.Error(), "canonical transcript file manager is required") {
		t.Fatalf("unconfigured terminal reader did not fail closed: %v", err)
	}
	reopenedStore := NewStore(reopened, nil)
	if err := reopenedStore.EnableTranscriptFiles(ctx, root); err != nil {
		t.Fatalf("cold enable: %v", err)
	}
	loaded, err := reopenedStore.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Response.Blocks[0].Text != response.Blocks[0].Text {
		t.Fatalf("strict cold transcript read returned %+v", loaded.Entries)
	}
	if loaded.Entries[0].WorkingTurns == nil || loaded.Entries[0].WorkingTurns.Revision != 1 || len(loaded.Entries[0].WorkingTurns.Turns) != 1 {
		t.Fatalf("working turns were not retained in the canonical file: %+v", loaded.Entries[0].WorkingTurns)
	}
	page, err := reopenedStore.ReadFrames(ctx, f.attachment, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	foundResult := false
	for _, frame := range page.Frames {
		if frame.EventKey == "result" {
			var loadedResult seam.Result
			if err := json.Unmarshal(frame.Payload, &loadedResult); err != nil {
				t.Fatal(err)
			}
			if loadedResult.Response == nil || loadedResult.Response.Blocks[0].Text != response.Blocks[0].Text {
				t.Fatalf("terminal result file read = %+v", loadedResult.Response)
			}
			foundResult = true
		}
	}
	if !foundResult {
		t.Fatal("cold frame page omitted canonical terminal result")
	}

	route, err := reopenedStore.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := reopenedStore.OpenEndpoint(ctx, "partial-hydration-test-host")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := reopenedStore.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "file-resume-2", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	f2 := f
	f2.store, f2.route = reopenedStore, route.Target
	f2.attachment = seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID,
		AttachmentRevision: resumed.Attachment.Revision, ConversationID: route.Target.ConversationID}
	input2 := seam.TextContent("second durable input")
	cmd2, _ := f2.begin(t, "file-op-2", "file-command-2", "file-message-2", input2)
	response2 := seam.TextContent("second durable response")
	envelope2 := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd2.OperationID,
		Causal: seam.Causal{ConversationID: cmd2.ConversationID, CommandID: cmd2.CommandID, MessageID: cmd2.MessageID}}
	result2 := seam.Result{Envelope: envelope2, StandingAgentID: cmd2.StandingAgentID,
		ConversationID: cmd2.ConversationID, MessageID: cmd2.MessageID, MessageGeneration: cmd2.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response2, ConversationHeadID: cmd2.ConversationHeadID,
		ConversationGeneration: cmd2.ExpectedConversationGeneration, ReceiptID: "file-receipt-2"}
	receipt2 := seam.Receipt{Envelope: envelope2, ReceiptID: result2.ReceiptID, CommandID: cmd2.CommandID, Outcome: seam.OutcomeCompleted}
	if _, err := reopenedStore.CommitCompleted(ctx, result2, receipt2, input2); err != nil {
		t.Fatalf("post-reopen file-backed commit: %v", err)
	}
}

func TestMigrateProfileTranscriptsRetainsSqlRollbackBodies(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	input := seam.TextContent("legacy accepted input")
	cmd, _ := f.begin(t, "legacy-file-op", "legacy-file-command", "legacy-file-message", input)
	response := seam.TextContent("legacy retained response")
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID,
		Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response, ConversationHeadID: cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "legacy-file-receipt"}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	var originalBody string
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := read.QueryRow(ctx, `SELECT content_json FROM messages WHERE message_id=?`, cmd.MessageID).Scan(&originalBody); err != nil {
		_ = read.Close()
		t.Fatal(err)
	}
	_ = read.Close()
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
	if err := f.ledger.Close(); err != nil {
		t.Fatal(err)
	}

	profileRoot := filepath.Join(t.TempDir(), "copied-profile")
	if err := os.MkdirAll(profileRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	profileLedger := filepath.Join(profileRoot, "profile.db")
	source, err := os.Open(f.database)
	if err != nil {
		t.Fatal(err)
	}
	destination, err := os.Create(profileLedger)
	if err != nil {
		_ = source.Close()
		t.Fatal(err)
	}
	if _, err := io.Copy(destination, source); err != nil {
		_ = source.Close()
		_ = destination.Close()
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := destination.Close(); err != nil {
		t.Fatal(err)
	}

	copied, err := ledger.Open(ctx, profileLedger, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	store := NewStore(copied, nil)
	root := filepath.Join(profileRoot, "transcripts")
	backup := filepath.Join(profileRoot, "retained.db")
	migration, err := MigrateProfileTranscripts(ctx, store, profileRoot, root, backup)
	if err != nil {
		t.Fatal(err)
	}
	if !migration.Complete || migration.MessageCount != 2 || migration.ResultCount != 1 {
		t.Fatalf("migration receipt = %+v", migration)
	}
	loaded, err := store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Input.Blocks[0].Text != input.Blocks[0].Text ||
		loaded.Entries[0].Response == nil || loaded.Entries[0].Response.Blocks[0].Text != response.Blocks[0].Text {
		t.Fatalf("migrated transcript = %+v", loaded.Entries)
	}
	var retainedBody string
	read, err = copied.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := read.QueryRow(ctx, `SELECT content_json FROM messages WHERE message_id=?`, cmd.MessageID).Scan(&retainedBody); err != nil {
		_ = read.Close()
		t.Fatal(err)
	}
	_ = read.Close()
	if retainedBody != originalBody {
		t.Fatal("migration changed the legacy SQL rollback body")
	}
}

// A copied profile opens the transcripts in its own folder as they are: no
// relocation step, no re-verification of the copy (Jeff, 2026-10-27).
func TestCopiedTranscriptFolderOpensAsIs(t *testing.T) {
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
	profileRoot := filepath.Dir(f.database)
	sourceRoot := filepath.Join(profileRoot, "transcripts")
	if err := f.store.EnableTranscriptFiles(ctx, sourceRoot); err != nil {
		t.Fatal(err)
	}
	input := seam.TextContent("relocation input")
	cmd, _ := f.begin(t, "relocate-op", "relocate-command", "relocate-message", input)
	response := seam.TextContent("relocation response")
	envelope := seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID, Causal: seam.Causal{ConversationID: cmd.ConversationID, CommandID: cmd.CommandID, MessageID: cmd.MessageID}}
	result := seam.Result{Envelope: envelope, StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: &response, ConversationHeadID: cmd.ConversationHeadID, ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "relocate-receipt"}
	receipt := seam.Receipt{Envelope: envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	destinationRoot := filepath.Join(profileRoot, "transcripts-relocated")
	if err := copyTranscriptTree(sourceRoot, destinationRoot); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.Open(ctx, f.database, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	store := NewStore(reopened, nil)
	if err := store.EnableTranscriptFiles(ctx, destinationRoot); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Response == nil || loaded.Entries[0].Response.Blocks[0].Text != response.Blocks[0].Text {
		t.Fatalf("copied transcript read = %+v", loaded.Entries)
	}
}

func copyTranscriptTree(source, destination string) error {
	if err := os.MkdirAll(destination, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err := copyTranscriptTree(filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())); err != nil {
				return err
			}
			continue
		}
		input, err := os.Open(filepath.Join(source, entry.Name()))
		if err != nil {
			return err
		}
		output, err := os.Create(filepath.Join(destination, entry.Name()))
		if err != nil {
			_ = input.Close()
			return err
		}
		_, copyErr := io.Copy(output, input)
		closeInErr := input.Close()
		closeOutErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeInErr != nil {
			return closeInErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
	}
	return nil
}
