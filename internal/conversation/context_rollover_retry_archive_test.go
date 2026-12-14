package conversation

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A rollover whose successor fact append failed keeps its predecessor out of
// an archive until the retry lands: the archive waits instead of removing the
// active transcript the retry reads, and the retry then finishes the rollover.
func TestFailedRolloverAppendHoldsPredecessorArchiveUntilRetry(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	id := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: id, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: id, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	var failing atomic.Bool
	failing.Store(true)
	previous := transcriptFileWrite
	transcriptFileWrite = func(file *os.File, body []byte) (int, error) {
		if failing.Load() && bytes.Contains(body, []byte(id)) {
			return 0, errors.New("synthetic storage outage")
		}
		return previous(file, body)
	}
	t.Cleanup(func() { transcriptFileWrite = previous })
	if _, err := s.CommitContextRollover(context.Background(), id); err == nil {
		t.Fatal("the rollover committed although its successor fact append failed")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID})
		done <- err
	}()
	select {
	case err := <-done:
		cancel()
		t.Fatalf("the predecessor was archived while its rollover's retry was pending: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("archive wait ended with %v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("archive cancellation stuck")
	}
	if _, err := readCoordinate(context.Background(), from.ConversationID); err != nil {
		t.Fatalf("the predecessor's transcript is gone: %v", err)
	}

	failing.Store(false)
	committed, err := s.CommitContextRollover(context.Background(), id)
	if err != nil || committed.Phase != "committed" || committed.Successor == nil {
		t.Fatalf("the retry did not finish the rollover: %+v %v", committed, err)
	}
	if _, err = readCoordinate(context.Background(), committed.Successor.ConversationID); err != nil {
		t.Fatalf("the successor is not readable: %v", err)
	}
	if rolloverSettlementPending(from.ConversationID, committed.Successor.ConversationID) {
		t.Fatal("the rollover still holds its conversations after the retry landed")
	}
}
