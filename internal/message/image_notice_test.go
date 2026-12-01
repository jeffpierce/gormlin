package message

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageNoticeInboxStore struct {
	seam.MessageStore
	seam.InboxStore
	mu    sync.Mutex
	items []seam.InboxItem
}

func (s *imageNoticeInboxStore) ListInbox(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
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

func (s *imageNoticeInboxStore) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	origin, source := seam.InboxOriginOperator, ""
	if cmd.HostAuthored {
		origin, source = seam.InboxOriginWake, "Host"
	}
	item := seam.InboxItem{ItemID: cmd.ItemID, ConversationID: cmd.ConversationID, Origin: origin, SourceRef: source,
		Content: cmd.Content, State: seam.InboxStatePending}
	s.items = append(s.items, item)
	return item, nil
}

func TestQueueImagePresentationNoticeUsesHostInboxAndDedupes(t *testing.T) {
	store := &imageNoticeInboxStore{}
	a := &Authority{store: store, closing: true}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}
	coord := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: "attachment", AttachmentRevision: 1, ConversationID: "conversation"}
	first, err := a.QueueImagePresentationNotice(context.Background(), coord, "Host: the operator did not see image deadbeef", "digest", "decode")
	if err != nil || !first {
		t.Fatalf("first note queued=%v err=%v", first, err)
	}
	second, err := a.QueueImagePresentationNotice(context.Background(), coord, "Host: the operator did not see image deadbeef", "digest", "decode")
	if err != nil || second {
		t.Fatalf("duplicate note queued=%v err=%v", second, err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.items) != 1 || store.items[0].Origin != seam.InboxOriginWake || store.items[0].SourceRef != "Host" || store.items[0].Content.Blocks[0].Text == "" {
		t.Fatalf("host inbox record = %+v", store.items)
	}
}
