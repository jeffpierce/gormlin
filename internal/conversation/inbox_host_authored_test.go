package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostAuthoredInboxRemainsDistinctFromOperatorInput(t *testing.T) {
	s, target, _ := rehomeFixture(t)
	item, err := s.SubmitInbox(context.Background(), seam.InboxSubmit{
		AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: target.ConversationID},
		ItemID:               seam.NewOpaqueID(), Content: seam.TextContent("Host: the operator did not see image abcd"), Mode: "accumulate", HostAuthored: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.Origin != seam.InboxOriginWake || item.SourceRef != "Host" || item.Send == nil || item.Send.Origin == nil ||
		item.Send.Origin.InboxOperator == nil || *item.Send.Origin.InboxOperator {
		t.Fatalf("host-authored inbox provenance = %+v", item)
	}
}

func TestHostImageNoteDoesNotCreatePendingActivationOwner(t *testing.T) {
	s, _, target := rehomeFixture(t)
	ctx := context.Background()
	endpoint := seam.SurfaceEndpoint{EndpointID: "host", PrincipalID: "principal"}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: target.ConversationID}
	if _, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(),
		Content: seam.TextContent("Host: the operator did not see image aaaa (tool) on desktop: decode"), Mode: "accumulate", HostAuthored: true}); err != nil {
		t.Fatal(err)
	}
	owners, err := s.ListPendingInboxOwners(ctx, endpoint)
	if err != nil || len(owners) != 0 {
		t.Fatalf("host-only activation owners=%+v err=%v, want none", owners, err)
	}
	if _, err = s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: seam.NewOpaqueID(),
		Content: seam.TextContent("operator follow-up"), Mode: "accumulate"}); err != nil {
		t.Fatal(err)
	}
	owners, err = s.ListPendingInboxOwners(ctx, endpoint)
	if err != nil || len(owners) != 1 || owners[0].ConversationID != target.ConversationID {
		t.Fatalf("mixed activation owners=%+v err=%v, want target conversation", owners, err)
	}
}
