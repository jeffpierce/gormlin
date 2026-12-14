package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingPolicyDoesNotOmitConcurrentEdit(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	wake := rehomeWake(t, s, target)
	s.inboxSourcePolicy = func(ctx context.Context, item seam.InboxItem) (string, error) {
		_, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "editor"}, ConversationID: target.ConversationID},
			ItemID: item.ItemID, ExpectedRevision: item.Revision, Content: seam.TextContent("edited input")}, false)
		return "source_stopped", err
	}
	// The edited item is left out of this batch, which counts as changed.
	if items, changed, err := s.pendingInbox(ctx, target.ConversationID, false); err != nil || !changed || len(items) != 0 {
		t.Fatalf("policy race batch: %+v changed=%v %v", items, changed, err)
	}
	items, _, err := s.pendingInbox(ctx, target.ConversationID, false)
	if err != nil || len(items) != 1 || items[0].ItemID != wake.WorkOriginID || items[0].EditedBy != "editor" || items[0].Content.Blocks[0].Text != "edited input" {
		t.Fatalf("edited pending input: %+v %v", items, err)
	}
}
