package conversation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnarchiveHonorsConversationLifecycle(t *testing.T) {
	s, from := localGateArchiveFixture(t)
	cmd := seam.ConversationArchiveCommand{ConversationID: from.ConversationID}
	if _, err := s.ArchiveConversation(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(context.Background(), string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.UnarchiveConversation(ctx, cmd)
		done <- err
	}()
	select {
	case err := <-done:
		lease.Release()
		t.Fatalf("unarchive escaped held lifecycle lease: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	err = <-done
	lease.Release()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unarchive while lease held: %v", err)
	}
	active, _, err := s.transcriptFiles.path(string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(active); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled unarchive moved transcript: %v", err)
	}
	if _, err := s.UnarchiveConversation(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("unarchive retry did not restore transcript: %v", err)
	}
}
