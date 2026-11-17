package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A waiting message handed to the running turn is settled as delivered when
// the provider took it, and returns to waiting when it did not.
func TestInboxSteerDeliversOrReturnsToWaiting(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxStartHoldFixture(t)
	first, second := cmd.InboxItems[0], cmd.InboxItems[1]
	operation := seam.NewOpaqueID()
	if ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, first); err != nil || !ok {
		t.Fatalf("prepare: ok=%v err=%v", ok, err)
	}
	if ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, first); err != nil || ok {
		t.Fatalf("an item already handed to the turn was handed over again: ok=%v err=%v", ok, err)
	}
	if err := s.FinishInbox(ctx, []seam.OpaqueID{first}, operation, seam.InboxStateDelivered, ""); err != nil {
		t.Fatal(err)
	}
	if item, ok := s.ReadInboxItem(first); !ok || item.State != seam.InboxStateDelivered {
		t.Fatalf("delivered item: %+v", item)
	}
	if ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, second); err != nil || !ok {
		t.Fatalf("prepare second: ok=%v err=%v", ok, err)
	}
	if err := s.FinishInbox(ctx, []seam.OpaqueID{second}, operation, seam.InboxStatePending, ""); err != nil {
		t.Fatal(err)
	}
	item, ok := s.ReadInboxItem(second)
	if !ok || item.State != seam.InboxStatePending {
		t.Fatalf("refused item did not return to waiting: %+v", item)
	}
	if items, err := s.PrepareInboxStart(ctx, target.ConversationID); err != nil || len(items) != 1 || items[0].ItemID != second {
		t.Fatalf("waiting item is not offered to the next turn: %d %v", len(items), err)
	}
}
