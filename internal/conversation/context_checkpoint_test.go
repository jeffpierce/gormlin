package conversation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextCheckpointDurableReplayAndLoad(t *testing.T) {
	f := makeOrphanFixture(t, true)
	target := seam.ContextCheckpointTarget{ConversationID: f.command.ConversationID, HeadID: f.command.ConversationHeadID,
		Generation: f.command.ExpectedConversationGeneration, OperationID: f.accepted.OperationID}
	cp := seam.ContextCheckpoint{ID: "checkpoint-1", ConversationID: target.ConversationID, CoveredHeadID: target.HeadID,
		CoveredGeneration: target.Generation, WorkingOperationID: target.OperationID, SourceDigest: "sha256:source-v1",
		Summary: "retained facts from the accepted prompt source", CreatedByOperationID: target.OperationID, CreatedAt: time.Now().UTC()}
	if err := f.store.SaveContextCheckpoint(context.Background(), target, cp); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	if err := f.store.SaveContextCheckpoint(context.Background(), target, cp); err != nil {
		t.Fatalf("replay identical checkpoint: %v", err)
	}
	loaded, err := f.store.LoadContextCheckpoint(context.Background(), target)
	if err != nil || loaded == nil || loaded.ID != cp.ID || loaded.Summary != cp.Summary {
		t.Fatalf("loaded checkpoint = %#v, %v", loaded, err)
	}
	changed := cp
	changed.Summary = "different summary"
	if err = f.store.SaveContextCheckpoint(context.Background(), target, changed); err == nil || !strings.Contains(err.Error(), "different immutable content") {
		t.Fatalf("changed checkpoint replay error = %v", err)
	}
}
