package message

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type observedImageNoticeStore struct {
	seam.MessageStore
	seam.InboxStore
	seam.InboxActivationStore
	prepareCalls atomic.Int32
}

func (s *observedImageNoticeStore) PrepareInboxStart(ctx context.Context, id seam.OpaqueID) ([]seam.InboxItem, error) {
	s.prepareCalls.Add(1)
	return s.InboxStore.PrepareInboxStart(ctx, id)
}

func TestHostImageNoteStaysPendingAcrossResumeAndOperationEndSchedule(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("flush jobs: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close homes: %v", err)
		}
	})
	store := conversation.NewStore(h, nil)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "image-notice-test-host")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, Title: "image notice activation",
	})
	if err != nil {
		t.Fatal(err)
	}
	coord, err := store.CurrentSendAttachment(ctx, endpoint, created.Conversation.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	observed := &observedImageNoticeStore{MessageStore: store, InboxStore: store, InboxActivationStore: store}
	a := New(Config{Store: observed})
	t.Cleanup(a.Close)
	status, err := a.QueueImagePresentationNotice(ctx, coord, "Host: the operator did not see image aaaa (generated) on desktop: decode", "digest", "decode")
	if err != nil || status != "queued" {
		t.Fatalf("queue image note status=%q err=%v", status, err)
	}
	if err := a.ResumePendingInbox(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if observed.prepareCalls.Load() != 0 {
		t.Fatalf("startup activation inspected %d host-only batch(es), want none", observed.prepareCalls.Load())
	}
	a.scheduleInbox(coord.ConversationID) // operation-end receipt calls this same scheduler
	a.activeWG.Wait()
	if observed.prepareCalls.Load() != 1 {
		t.Fatalf("operation-end scheduler inspected %d batches, want the one pending host-only batch", observed.prepareCalls.Load())
	}
	items, err := store.ListInbox(ctx, coord)
	if err != nil || len(items) != 1 || items[0].State != seam.InboxStatePending || !items[0].IsHostImageNote() {
		t.Fatalf("host note after startup and operation-end activation = %+v err=%v", items, err)
	}
}
