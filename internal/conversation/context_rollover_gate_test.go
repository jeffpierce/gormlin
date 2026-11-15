package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func rolloverGateIntent(from seam.ConversationCoordinate) seam.OpaqueID {
	id := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: id, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: id, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	return id
}

func TestRolloverGateEnqueueFirst(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := rolloverGateIntent(from)
	cmd := localGateCommand(from.ConversationID)
	cmd.InterruptOperationID = seam.NewOpaqueID()
	item, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	rollover, err := s.CommitContextRollover(ctx, id)
	if err != nil || rollover.Successor == nil {
		t.Fatalf("commit: %+v %v", rollover, err)
	}
	got, found := s.ReadInboxItem(item.ItemID)
	if !found || got.ConversationID != rollover.Successor.ConversationID || got.InterruptOperationID != item.InterruptOperationID || got.Send.MessageID != item.Send.MessageID {
		t.Fatalf("moved item: %+v", got)
	}
}

func TestRolloverGateRolloverFirst(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := rolloverGateIntent(from)
	f := s.flight()
	f.mu.Lock() // pause commit after it obtains its ordered lifecycle lease
	done := make(chan error, 1)
	go func() { _, err := s.CommitContextRollover(ctx, id); done <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
		lease, err := s.homes.ConversationLifecycle().Acquire(probeCtx, string(from.ConversationID))
		cancel()
		if err != nil {
			break
		}
		lease.Release()
		if time.Now().After(deadline) {
			f.mu.Unlock()
			t.Fatal("rollover did not acquire lifecycle lease")
		}
	}
	cmd := localGateCommand(from.ConversationID)
	submitted := make(chan error, 1)
	go func() { _, err := s.SubmitInbox(ctx, cmd); submitted <- err }()
	f.mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rollover stuck")
	}
	select {
	case err := <-submitted:
		if !errors.Is(err, seam.ErrInboxSuccessorChanged) {
			t.Fatalf("submission result: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("submission stuck")
	}
	if _, ok := s.ReadInboxItem(cmd.ItemID); ok {
		t.Fatal("old predecessor accepted input")
	}
}
