package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxSteerFixture queues two operator messages in one conversation.
func inboxSteerFixture(t *testing.T) (*Store, seam.ConversationCoordinate, seam.SendCommand) {
	t.Helper()
	s, target, _ := rehomeFixture(t)
	ctx := context.Background()
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: "principal"}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint}
	live.mu.Unlock()
	t.Cleanup(func() { live.mu.Lock(); delete(live.endpoints, endpoint.EndpointID); live.mu.Unlock() })
	attachment, err := openAttachment(ctx, endpoint, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	for _, text := range []string{"first", "second"} {
		if _, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(), Content: seam.TextContent(text), Mode: "accumulate"}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 2 {
		t.Fatalf("batch: %+v %v", items, err)
	}
	cmd := *items[0].Send
	cmd.InboxItems = []seam.OpaqueID{items[0].ItemID, items[1].ItemID}
	return s, target, cmd
}

// A waiting message handed to the running turn is settled as delivered when
// the provider took it, and returns to waiting when it did not.
func TestInboxSteerDeliversOrReturnsToWaiting(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxSteerFixture(t)
	first, second := cmd.InboxItems[0], cmd.InboxItems[1]
	operation := seam.NewOpaqueID()
	if _, ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, first); err != nil || !ok {
		t.Fatalf("prepare: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, first); err != nil || ok {
		t.Fatalf("an item already handed to the turn was handed over again: ok=%v err=%v", ok, err)
	}
	if err := s.FinishInbox(ctx, []seam.OpaqueID{first}, operation, seam.InboxStateDelivered, ""); err != nil {
		t.Fatal(err)
	}
	if item, ok := s.ReadInboxItem(first); !ok || item.State != seam.InboxStateDelivered {
		t.Fatalf("delivered item: %+v", item)
	}
	if _, ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, operation, second); err != nil || !ok {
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
