package conversation

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localReentrantSink struct {
	store  *Store
	mu     sync.Mutex
	events []string
}

func (s *localReentrantSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if _, err := s.store.ListInbox(context.Background(), seam.AttachmentCoordinate{ConversationID: seam.OpaqueID(scope)}); err != nil {
		panic(err)
	}
	s.mu.Lock()
	s.events = append(s.events, string(topic)+"/"+scope)
	s.mu.Unlock()
}
func localFinish(t *testing.T, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inbox callback did not return")
	}
}
func TestLocalInboxStateSinkReentry(t *testing.T) {
	s, from, to := rehomeFixture(t)
	ctx := context.Background()
	sink := &localReentrantSink{store: s}
	s.SetStateChangeSink(sink)
	cmd := seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID}, ItemID: seam.NewOpaqueID(), Content: seam.TextContent("first"), Mode: "accumulate"}
	var first seam.InboxItem
	localFinish(t, func() error { var err error; first, err = s.SubmitInbox(ctx, cmd); return err })
	localFinish(t, func() error {
		_, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: cmd.AttachmentCoordinate, ItemID: cmd.ItemID, ExpectedRevision: first.Revision, Content: seam.TextContent("edited")}, false)
		return err
	})
	localFinish(t, func() error { _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); return err })
	sink.mu.Lock()
	n := len(sink.events)
	sink.mu.Unlock()
	if n < 3 {
		t.Fatalf("missing notifications: %d", n)
	}
}
func TestLocalWakeStopRevalidatesAfterReentry(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	ctx := context.Background()
	wake := rehomeWake(t, s, from)
	sink := &localReentrantSink{store: s}
	s.SetStateChangeSink(sink)
	calls := 0
	producer, err := s.NewWorkProducer(ctx, wake.Producer, func(ctx context.Context, _ seam.WorkProducerIdentity, _ int64) error {
		calls++
		if calls == 1 {
			item, found := s.ReadInboxItem(wake.WorkOriginID)
			if !found {
				return fmt.Errorf("wake missing")
			}
			_, editErr := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID, Endpoint: seam.SurfaceEndpoint{PrincipalID: "editor"}}, ItemID: item.ItemID, ExpectedRevision: item.Revision, Content: seam.TextContent("changed while validating")}, false)
			return editErr
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var reply seam.WakeStopReply
	localFinish(t, func() error {
		var stopErr error
		reply, stopErr = s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: 1})
		return stopErr
	})
	if calls != 2 || reply.Disposition != "stopped" {
		t.Fatalf("calls=%d reply=%+v", calls, reply)
	}
	item, found := s.ReadInboxItem(wake.WorkOriginID)
	if !found || item.State != "removed" || item.Content.Blocks[0].Text != "changed while validating" {
		t.Fatalf("item=%+v", item)
	}
}
