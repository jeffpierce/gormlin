package message

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageNoticeInboxStore struct {
	seam.MessageStore
	seam.InboxStore
	mu        sync.Mutex
	items     []seam.InboxItem
	submitErr error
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

func TestQueueImagePresentationNoticeTreatsRetainedIdentityAsAlready(t *testing.T) {
	store := &imageNoticeInboxStore{submitErr: seam.TypedError{Code: seam.CodeConversationActionConflict,
		UnderlyingCause: seam.UnderlyingCause{Type: "inbox_item_identity_conflict"}}}
	coord := seam.AttachmentCoordinate{ConversationID: "conversation"}
	status, err := QueueImagePresentationNotice(context.Background(), store, coord, "Host: image not shown", "digest", "decode")
	if err != nil || status != "already" {
		t.Fatalf("retained duplicate status=%q err=%v", status, err)
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		t.Fatalf("identity conflict escaped as queue error: %+v", typed)
	}
}

func (s *imageNoticeInboxStore) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.submitErr != nil {
		return seam.InboxItem{}, s.submitErr
	}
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
	if err != nil || first != "queued" {
		t.Fatalf("first note queued=%v err=%v", first, err)
	}
	second, err := a.QueueImagePresentationNotice(context.Background(), coord, "Host: the operator did not see image deadbeef", "digest", "decode")
	if err != nil || second != "already" {
		t.Fatalf("duplicate note queued=%v err=%v", second, err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.items) != 1 || store.items[0].Origin != seam.InboxOriginWake || store.items[0].SourceRef != "Host" || store.items[0].Content.Blocks[0].Text == "" {
		t.Fatalf("host inbox record = %+v", store.items)
	}
}

func TestQueueImagePresentationNoticeCapsPendingNotesPerConversation(t *testing.T) {
	store := &imageNoticeInboxStore{}
	for i := 0; i < maxPendingImageNotesPerConversation; i++ {
		store.items = append(store.items, seam.InboxItem{ItemID: seam.OpaqueID("existing-" + string(rune('a'+i))),
			ConversationID: "conversation", Origin: seam.InboxOriginWake, SourceRef: "Host", State: seam.InboxStatePending,
			Content: seam.TextContent("Host: the operator did not see image existing")})
	}
	status, err := QueueImagePresentationNotice(context.Background(), store, seam.AttachmentCoordinate{ConversationID: "conversation"},
		"Host: the operator did not see image new", "new-digest", "decode")
	if err != nil || status != "capped" {
		t.Fatalf("queue beyond pending-note cap status=%q err=%v", status, err)
	}
	if len(store.items) != maxPendingImageNotesPerConversation {
		t.Fatalf("pending note count=%d, want cap %d", len(store.items), maxPendingImageNotesPerConversation)
	}
}
