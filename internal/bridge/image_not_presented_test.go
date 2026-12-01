package bridge

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageNoticeAttachmentOwner struct{ seam.ConversationCatalogStore }

func (imageNoticeAttachmentOwner) CurrentSendAttachment(_ context.Context, endpoint seam.SurfaceEndpoint, conversation seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	return seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: "attachment", AttachmentRevision: 1, ConversationID: conversation}, nil
}

type imageNoticeInbox struct {
	seam.InboxStore
	mu    sync.Mutex
	items []seam.InboxItem
}

func (s *imageNoticeInbox) ListInbox(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var items []seam.InboxItem
	for _, item := range s.items {
		if item.ConversationID == coord.ConversationID {
			items = append(items, item)
		}
	}
	return items, nil
}

func (s *imageNoticeInbox) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := seam.InboxItem{ItemID: cmd.ItemID, ConversationID: cmd.ConversationID, Origin: seam.InboxOriginWake,
		SourceRef: "Host", Content: cmd.Content, State: seam.InboxStatePending}
	s.items = append(s.items, item)
	return item, nil
}

func TestImageNotPresentedReportQueuesOneHostNote(t *testing.T) {
	page, lanes := &fakePageChannel{}, NewLanes(nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	inbox := &imageNoticeInbox{}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Conversations: imageNoticeAttachmentOwner{}, SurfaceKind: "phone", Lanes: lanes, Log: slog.New(slog.DiscardHandler),
		ImageNotPresented: func(ctx context.Context, coordinate seam.AttachmentCoordinate, note, digest, cause string) (string, error) {
			return message.QueueImagePresentationNotice(ctx, inbox, coordinate, note, digest, cause)
		}}
	Attach(page, deps)
	digest := strings.Repeat("a", 64)
	for i, id := range []string{"image-failure-1", "image-failure-2"} {
		page.invoke("command", rawEnvelope(t, SchemaUIEvent, id, map[string]any{"level": "warn", "event": "chat.image.not_presented",
			"surface": "chat", "conversation_id": "conversation", "cause": "The image could not be decoded.", "fields": map[string]any{
				"object_digest": digest, "size_bytes": 42, "source": "child_result", "surface_kind": "desktop"}}))
		waitForPosts(t, page, i+1)
	}
	items, err := inbox.ListInbox(context.Background(), seam.AttachmentCoordinate{ConversationID: "conversation"})
	if err != nil || len(items) != 1 {
		t.Fatalf("queued host inbox items = %d err=%v, want one", len(items), err)
	}
	content := seam.InboxContent(items)
	if len(content.Blocks) != 1 || !strings.Contains(content.Blocks[0].Text, "image aaaaaaaaaaaa") ||
		!strings.Contains(content.Blocks[0].Text, "child_result") || !strings.Contains(content.Blocks[0].Text, "The image could not be decoded.") ||
		!strings.Contains(content.Blocks[0].Text, "on phone") || !content.Blocks[0].HostPromptMetadata {
		t.Fatalf("next-turn host content = %+v", content)
	}
}

func TestImageNotPresentedIgnoresPageSurfaceKind(t *testing.T) {
	event := seam.UIEvent{Level: seam.UIEventWarn, Event: "chat.image.not_presented", Surface: seam.UISurfaceChat,
		ConversationID: "conversation", Cause: "decode failed", Fields: map[string]seam.UIEventValue{
			"object_digest": strings.Repeat("a", 64), "source": "tool", "surface_kind": "phone"}}
	report, ok := imageNotPresentedReport(event)
	if !ok || report.source != "tool" {
		t.Fatalf("report = %+v, valid=%v", report, ok)
	}
	if got := trustedSurfaceKind(""); got != "desktop" {
		t.Fatalf("desktop surface = %q", got)
	}
	if got := trustedSurfaceKind("phone"); got != "phone" {
		t.Fatalf("phone surface = %q", got)
	}
}
