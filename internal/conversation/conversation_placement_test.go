package conversation

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// A held job result asks once a minute whether its parent chat still exists. The answer must come from the
// transcript files' metadata: an archived chat is in its month folder compressed, and only a chat in neither
// home is gone (settling its held result as undeliverable).
func TestPlaceConversationReadsArchivedPlacementWithoutParsing(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	store := NewStore(h, log)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	files, _, err := transcriptFilesForAuthority(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, "c1", factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.PlaceConversation(ctx, "c1"); err != nil || got != ConversationPlacementActive {
		t.Fatalf("active placement = %q, err %v", got, err)
	}
	if err := files.moveToArchive("c1"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.PlaceConversation(ctx, "c1"); err != nil || got != ConversationPlacementArchived {
		t.Fatalf("archived placement = %q, err %v", got, err)
	}
	if got, err := store.PlaceConversation(ctx, "never-saved"); err != nil || got != ConversationPlacementMissing {
		t.Fatalf("unknown placement = %q, err %v", got, err)
	}
	if _, err := files.removeTranscript("c1"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.PlaceConversation(ctx, "c1"); err != nil || got != ConversationPlacementMissing {
		t.Fatalf("deleted placement = %q, err %v", got, err)
	}
}
