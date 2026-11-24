package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCurrentSendAttachmentRequiresExactOpenTarget(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	desktop, err := s.OpenEndpoint(ctx, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := s.OpenEndpoint(ctx, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		live.mu.Lock()
		defer live.mu.Unlock()
		for id, a := range live.attachments {
			if a.EndpointID == desktop.EndpointID || a.EndpointID == viewer.EndpointID {
				delete(live.attachments, id)
			}
		}
		delete(live.endpoints, desktop.EndpointID)
		delete(live.endpoints, viewer.EndpointID)
	})
	target, err := openAttachment(ctx, viewer, from.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = openAttachment(ctx, desktop, to.ConversationID); err != nil {
		t.Fatal(err)
	}
	got, err := s.CurrentSendAttachment(ctx, viewer, from.ConversationID)
	if err != nil || got.AttachmentID != target.AttachmentID || got.AttachmentRevision != target.Revision {
		t.Fatalf("open target = %+v, %v", got, err)
	}
	refused := func(endpoint seam.SurfaceEndpoint, id seam.OpaqueID, cause string) {
		t.Helper()
		_, err := s.CurrentSendAttachment(ctx, endpoint, id)
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeAttachmentStale || typed.UnderlyingCause.Type != cause {
			t.Fatalf("expected %s, got %v", cause, err)
		}
	}
	refused(viewer, to.ConversationID, "conversation_not_open_here")
	impostor := viewer
	impostor.HostID = desktop.HostID
	refused(impostor, from.ConversationID, "endpoint_unavailable_or_mismatched")
	if _, err := closeAttachment(ctx, target.AttachmentID); err != nil {
		t.Fatal(err)
	}
	refused(viewer, from.ConversationID, "conversation_not_open_here")
	if _, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: to.ConversationID}); err != nil {
		t.Fatal(err)
	}
	refused(desktop, to.ConversationID, "conversation_not_open_here")
	if err := s.CloseEndpoint(ctx, viewer); err != nil {
		t.Fatal(err)
	}
	refused(viewer, from.ConversationID, "endpoint_unavailable_or_mismatched")
}

func TestExactInboxInterruptReplayDoesNotQueueAgain(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: "principal"}
	live.mu.Lock()
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint}
	live.mu.Unlock()
	attachment, err := openAttachment(ctx, endpoint, from.ConversationID)
	t.Cleanup(func() {
		live.mu.Lock()
		defer live.mu.Unlock()
		delete(live.endpoints, endpoint.EndpointID)
		delete(live.attachments, attachment.AttachmentID)
	})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := s.CurrentSendAttachment(ctx, endpoint, from.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	cmd := localGateCommand(from.ConversationID)
	cmd.AttachmentCoordinate, cmd.ExactTarget, cmd.Mode = coord, true, "interrupt"
	queued := 0
	cmd.OnQueued = func() { queued++ }
	cmd.InterruptOperationID = "original-turn"
	first, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.InterruptOperationID = "new-turn"
	cmd.FallbackBinding = &seam.BindingCoordinate{ModelBindingID: "new-turn-binding"}
	replay, err := s.SubmitInbox(ctx, cmd)
	if err != nil || replay.ItemID != first.ItemID || replay.InterruptOperationID != "original-turn" || queued != 1 {
		t.Fatalf("replay = %+v, %v, queued %d times", replay, err, queued)
	}
}
