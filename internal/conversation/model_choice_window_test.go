package conversation

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A saved record that only works until the process restarts is the failure
// this guards: the choice is read back from the transcript file on disk, by a
// new process (fresh in-memory state, freshly opened files), and a later route
// or effort change keeps it.
func TestWindowChoiceReadsBackFromDiskAfterARestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	open := func() {
		files, err := NewTranscriptFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := registerTranscriptFiles(h, files); err != nil {
			t.Fatal(err)
		}
	}
	const id = seam.OpaqueID("window-choice-conversation")
	open()
	resetLiveState()
	prior, found, err := loadConversationChoice(ctx, id)
	if err != nil || found || prior.window != "" {
		t.Fatalf("a new conversation has not chosen: %+v found=%v err=%v", prior, found, err)
	}
	if err := storeConversationChoice(ctx, id, liveModelChoice{window: seam.WindowChoiceFull, revision: 1}); err != nil {
		t.Fatal(err)
	}
	// A later route pick keeps the choice.
	if _, err := saveModelChoice(ctx, id, seam.RouteModelIntent{VendorModelID: "claude-haiku-5-5"}, "high"); err != nil {
		t.Fatal(err)
	}

	resetLiveState() // a new process
	open()
	got, found, err := loadConversationChoice(ctx, id)
	if err != nil || !found || got.window != seam.WindowChoiceFull || got.effort != "high" || got.revision != 2 {
		t.Fatalf("choice after restart = %+v found=%v err=%v", got, found, err)
	}
	if err := storeConversationChoice(ctx, id, liveModelChoice{window: seam.WindowChoicePriceLine, revision: 3}); err != nil {
		t.Fatal(err)
	}
	resetLiveState()
	open()
	if got, _, err := loadConversationChoice(ctx, id); err != nil || got.window != seam.WindowChoicePriceLine {
		t.Fatalf("changed choice after restart = %+v err=%v", got, err)
	}
}
