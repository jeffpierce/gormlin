package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHeldToolRoundReturnsExactDurableWakeClaims(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	op := seam.NewOpaqueID()
	batch, err := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: op, Conversation: target}, 0)
	if err != nil || len(batch.Items) != len(items) {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
	ids := make([]seam.OpaqueID, 0, len(items))
	for _, item := range batch.Items {
		ids = append(ids, item.ItemID)
	}
	if err := s.FinishInbox(ctx, ids, op, seam.InboxStatePending, seam.CauseGoalNotActive); err != nil {
		t.Fatal(err)
	}
	assertClaimsAborted(t, s, target, op, items)
	pending, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(pending) != len(items) {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	work.mu.Lock()
	turns := len(work.turns[op])
	work.mu.Unlock()
	if turns != 0 {
		t.Fatalf("released input retained %d working turns", turns)
	}
	t.Log("both durable claims have matching abort facts, both items are pending, and the unsent working turn is gone")
}
