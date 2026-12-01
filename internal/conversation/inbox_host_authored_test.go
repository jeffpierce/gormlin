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
