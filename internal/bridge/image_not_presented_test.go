package bridge

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageNoticeAttachmentOwner struct{ seam.ConversationCatalogStore }

func (imageNoticeAttachmentOwner) CurrentSendAttachment(_ context.Context, endpoint seam.SurfaceEndpoint, conversation seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	return seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: "attachment", AttachmentRevision: 1, ConversationID: conversation}, nil
}

func TestImageNotPresentedReportQueuesOneHostNote(t *testing.T) {
	page, lanes := &fakePageChannel{}, NewLanes(nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	var mu sync.Mutex
	queued := map[string]string{}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Conversations: imageNoticeAttachmentOwner{}, Lanes: lanes, Log: slog.New(slog.DiscardHandler),
		ImageNotPresented: func(_ context.Context, coordinate seam.AttachmentCoordinate, note, digest, cause string) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			key := string(coordinate.ConversationID) + "/" + digest + "/" + cause
			if _, exists := queued[key]; exists {
				return false, nil
			}
			queued[key] = note
			return true, nil
		}}
	Attach(page, deps)
	digest := strings.Repeat("a", 64)
	for i, id := range []string{"image-failure-1", "image-failure-2"} {
		page.invoke("command", rawEnvelope(t, SchemaUIEvent, id, map[string]any{"level": "warn", "event": "chat.image.not_presented",
			"surface": "chat", "conversation_id": "conversation", "cause": "image decode failed", "fields": map[string]any{
				"object_digest": digest, "size_bytes": 42, "source": "child_result"}}))
		waitForPosts(t, page, i+1)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queued) != 1 {
		t.Fatalf("queued host notes = %d, want one", len(queued))
	}
	for _, note := range queued {
		if !strings.Contains(note, "Host: the operator did not see image aaaaaaaaaaaa") || !strings.Contains(note, "child_result") || !strings.Contains(note, "image decode failed") {
			t.Fatalf("queued note = %q", note)
		}
	}
}
