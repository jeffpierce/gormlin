package conversation

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A compaction checkpoint is still in force after a restart. On 2026-11-10 it
// was kept only in memory: every restart sent the whole transcript to the
// provider again (340,767 input tokens) and compacted from scratch.
func TestContextCheckpointSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	first, err := homes.Open(root, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := seam.ContextCheckpoint{ID: "cp-restart", ConversationID: "conv-restart", CoveredGeneration: 3, Summary: "what happened so far"}
	if err := first.Files.AppendJSONL(contextCheckpointFile, checkpoint); err != nil {
		t.Fatal(err)
	}
	// A new process: new homes on the same data root. Binding clears the hub.
	second, err := homes.Open(root, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	NewStore(second, slog.Default())
	got, err := latestSavedCheckpoint(context.Background(), second, slog.Default(), "conv-restart", 10)
	if err != nil || got == nil || got.ID != "cp-restart" || got.Summary != "what happened so far" {
		t.Fatalf("checkpoints after restart = %+v, want the saved one", got)
	}
}
