package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func inboxStartHoldFixture(t *testing.T) (*Store, seam.ConversationCoordinate, seam.SendCommand) {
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
		_, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(), Content: seam.TextContent(text), Mode: "accumulate"})
		if err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 2 {
		t.Fatalf("batch: %+v %v", items, err)
	}
	cmd := *items[0].Send
	cmd.CommandID, cmd.MessageID = seam.NewOpaqueID(), seam.NewOpaqueID()
	cmd.InboxBatch, cmd.InboxItems, cmd.Input = items, []seam.OpaqueID{items[0].ItemID, items[1].ItemID}, seam.InboxContent(items)
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord}
	return s, target, cmd
}

func TestInboxStartHoldFencesActualOwners(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxStartHoldFixture(t)
	holdCtx, hold, err := s.ReserveInboxStart(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	operation := seam.NewOpaqueID()
	if err = hold.BindOperation(operation); err != nil {
		t.Fatal(err)
	}
	item, ok := s.ReadInboxItem(cmd.InboxItems[0])
	if !ok || item.Cause != "inbox_start_checking" {
		t.Fatalf("held item: %+v", item)
	}
	if _, err = s.PrepareInboxStart(ctx, target.ConversationID); err == nil {
		t.Fatal("unowned pump consumed held batch")
	}
	if _, err = s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: target.ConversationID}, ItemID: item.ItemID, ExpectedRevision: item.Revision, Content: seam.TextContent("edit")}, false); err == nil {
		t.Fatal("edited held input")
	}
	if _, err = s.MovePendingInbox(target.ConversationID, seam.NewOpaqueID()); err == nil {
		t.Fatal("moved held batch")
	}
	if err = s.claimInboxStart(holdCtx, cmd, operation); err != nil {
		t.Fatalf("original claim: %v", err)
	}
	if err = markInboxStartEntered(holdCtx, target.ConversationID, operation); err != nil {
		t.Fatal(err)
	}
	if err = s.settleInboxClaimAdmission(ctx, cmd.InboxItems, operation, true); err != nil {
		t.Fatal(err)
	}
	if err = hold.TransferAccepted(operation); err != nil {
		t.Fatal(err)
	}
	// Simulate message interruption after Store accepted the transfer but
	// before message recorded its acknowledgment.
	if err = hold.TransferAccepted(operation); err != nil {
		t.Fatalf("same-operation transfer retry: %v", err)
	}
	if err = hold.TransferAccepted(seam.NewOpaqueID()); err == nil {
		t.Fatal("different operation acknowledged transferred batch")
	}
	item, _ = s.ReadInboxItem(cmd.InboxItems[0])
	if item.State != seam.InboxStatePreparing || item.OperationID != operation || item.Cause != "" {
		t.Fatalf("transferred item: %+v", item)
	}
}

func TestInboxStartHoldNoEffectReleaseAndUnknownHold(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxStartHoldFixture(t)
	_, hold, err := s.ReserveInboxStart(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	operation := seam.NewOpaqueID()
	if err = hold.BindOperation(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.ReleaseBeforeEffect(); err != nil {
		t.Fatal(err)
	}
	_, hold, err = s.ReserveInboxStart(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err = hold.BindOperation(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.MarkPossibleEffect(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.ReleaseBeforeEffect(); err == nil {
		t.Fatal("possible-effect hold was released")
	}
	if err = hold.MarkUncertain(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.ReleaseBeforeEffect(); err == nil {
		t.Fatal("unknown outcome was released")
	}
	item, _ := s.ReadInboxItem(cmd.InboxItems[0])
	if item.Cause != "inbox_start_unknown" {
		t.Fatalf("unknown status: %+v", item)
	}
	marker, ok := hold.(interface{ MarkRecoveryUnavailable(seam.OpaqueID) error })
	if !ok || marker.MarkRecoveryUnavailable(operation) != nil {
		t.Fatal("could not expose unavailable recovery owner")
	}
	item, _ = s.ReadInboxItem(cmd.InboxItems[0])
	if item.Cause != "inbox_start_recovery_unavailable" {
		t.Fatalf("unavailable recovery status: %+v", item)
	}
	if err = hold.ReleaseBeforeEffect(); err == nil {
		t.Fatal("unavailable recovery released the unknown batch")
	}
	if _, err = s.PrepareInboxStart(ctx, target.ConversationID); err == nil {
		t.Fatal("unknown batch was offered again")
	}
}
