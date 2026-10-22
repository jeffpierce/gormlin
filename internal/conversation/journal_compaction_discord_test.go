package conversation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the shared contract between stream-journal compaction and the
// Discord sink: a Discord backlog keeps its deltas while an active cursor is
// behind, and a cursor that returns after compaction still delivers the
// whole answer from the canonical (file-hydrated) result body.
func TestCompactionKeepsDiscordBacklogWhole(t *testing.T) {
	ctx := context.Background()
	f := openPartialHydrationFixture(t)
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{TranscriptFileMigration(), JournalRetentionMigration()} {
		for _, statement := range migration.SQL {
			if _, err := tx.Exec(ctx, statement); err != nil {
				_ = tx.Rollback()
				t.Fatalf("migration %d: %v", migration.Version, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.EnableTranscriptFiles(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	endpoint, err := f.store.OpenEndpoint(ctx, "discord-compaction-test")
	if err != nil {
		t.Fatal(err)
	}
	destination := seam.DiscordDestination{IntegrationID: "integration", BotID: "bot", OperatorID: "operator", DMChannelID: "dm", BindingRev: 1, ConfigRev: 1}
	if out, err := f.store.EnqueueDiscordFrames(ctx, endpoint, destination, 100); err != nil || len(out) != 0 {
		t.Fatalf("attach Discord cursor: %v %v", out, err)
	}

	input := seam.TextContent("question")
	cmd, stamp := f.begin(t, "discord-op", "discord-command", "discord-message", input)
	for i, piece := range []string{"The whole ", "answer ", "arrives."} {
		delta := seam.TextContent(piece)
		f.append(t, cmd, stamp, "stream:"+string(rune('0'+i)), seam.SchemaStreamEvent, seam.StreamEvent{
			Envelope: seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: cmd.OperationID, CreatedAt: stamp},
			Sequence: int64(i), EventType: seam.StreamContentDelta, Delta: &delta})
	}
	response := seam.TextContent("The whole answer arrives.")
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: cmd.OperationID, CreatedAt: stamp},
		StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, MessageID: cmd.MessageID,
		MessageGeneration: cmd.MessageGeneration, Outcome: seam.OutcomeCompleted, Response: &response,
		ConversationHeadID: cmd.ConversationHeadID, ConversationGeneration: cmd.ExpectedConversationGeneration, ReceiptID: "discord-receipt"}
	receipt := seam.Receipt{Envelope: result.Envelope, ReceiptID: result.ReceiptID, CommandID: cmd.CommandID, Outcome: result.Outcome}
	if _, err := f.store.CommitCompleted(ctx, result, receipt, input); err != nil {
		t.Fatal(err)
	}

	later := StreamCompactionPolicy{Now: func() time.Time { return time.Now().Add(time.Hour) }}
	pass, err := f.store.CompactSettledStreams(ctx, later)
	if err != nil || pass.Operations != 0 || pass.HeldForDiscord != 1 {
		t.Fatalf("pass with the Discord cursor behind = %+v, %v; want the operation held", pass, err)
	}

	// Main moves away (the cursor goes inactive), compaction takes the deltas,
	// then Main comes back and the cursor resumes where it stopped.
	write, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = write.Exec(ctx, `UPDATE discord_delivery_cursors SET active=0`); err != nil {
		_ = write.Rollback()
		t.Fatal(err)
	}
	if err = write.Commit(); err != nil {
		t.Fatal(err)
	}
	pass, err = f.store.CompactSettledStreams(ctx, later)
	if err != nil || pass.Operations != 1 || pass.Frames != 3 {
		t.Fatalf("pass after the cursor left = %+v, %v; want three delta frames removed", pass, err)
	}
	out, err := f.store.EnqueueDiscordFrames(ctx, endpoint, destination, 100)
	if err != nil || len(out) != 1 {
		t.Fatalf("resumed Discord projection = %v, %v; want one delivery", out, err)
	}
	var text strings.Builder
	for _, chunk := range out[0].Chunks {
		text.WriteString(chunk.Content)
	}
	if text.String() != "The whole answer arrives." {
		t.Fatalf("Discord delivery text = %q; want the whole answer", text.String())
	}
}
