package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Unreadable rollover records, in the predecessor's own transcript and in an
// unrelated one, do not stop a new rollover from that predecessor.
func TestBeginRolloverIgnoresUnreadableRolloverRecords(t *testing.T) {
	ctx := context.Background()
	s, from, unrelated := rehomeFixture(t)
	unreadableRolloverRecord(t, s.transcriptFiles, string(from.ConversationID))
	unreadableRolloverRecord(t, s.transcriptFiles, string(unrelated.ConversationID))
	if err := s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "local-fixture", PrincipalID: "fixture"}
	attachment, err := openAttachment(ctx, endpoint, from.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	start := seam.ContextRolloverStart{CommandID: seam.NewOpaqueID(),
		Attachment:     seam.AttachmentCoordinate{AttachmentID: attachment.AttachmentID, ConversationID: from.ConversationID, Endpoint: endpoint},
		ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation, Trigger: "manual", PreparedSession: "session", PreparedHandoff: "handoff", Scope: &seam.PalaceBootstrapScope{}}
	t.Cleanup(func() {
		live.mu.Lock()
		delete(live.attachments, attachment.AttachmentID)
		live.mu.Unlock()
		hub.mu.Lock()
		delete(hub.rollovers, start.CommandID)
		for i, id := range hub.rolloverOrder {
			if id == start.CommandID {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	view, err := s.BeginContextRollover(ctx, start)
	if err != nil || view.CommandID != start.CommandID {
		t.Fatalf("unreadable records blocked a rollover: %+v %v", view, err)
	}
	replayed, err := s.BeginContextRollover(ctx, start)
	if err != nil || replayed.CommandID != view.CommandID {
		t.Fatalf("exact admitted command did not replay: %+v %v", replayed, err)
	}
	changed := start
	changed.PreparedHandoff = "different"
	if _, err = s.BeginContextRollover(ctx, changed); err == nil {
		t.Fatal("changed request reused an existing command")
	}
}
