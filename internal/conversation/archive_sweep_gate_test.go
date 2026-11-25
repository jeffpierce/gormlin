package conversation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// A sweep never queues behind hub.action: with a person's catalog action holding it, the sweep leaves the
// conversation where it is and says why, for both the archive and the delete.
func TestStorageSweepGivesWayToACatalogAction(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	hub.action.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{})
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		hub.action.Unlock()
		t.Fatal("the sweep waited for hub.action")
	}
	hub.action.Unlock()
	var busy *ArchiveBusyError
	if !errors.As(err, &busy) || len(busy.Reasons) != 1 || busy.Reasons[0] != "catalog_action_busy" {
		t.Fatalf("archive while hub.action is held = %v, want catalog_action_busy", err)
	}
	if _, statErr := os.Stat(filepathOf(files, from.ConversationID)); statErr != nil {
		t.Fatalf("the transcript was touched: %v", statErr)
	}
	if left := leftovers(t, files); len(left) != 0 {
		t.Fatalf("temporary compressed copy left behind: %v", left)
	}

	if _, err = s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	gz := mustArchivePath(t, files, string(from.ConversationID)) + gzSuffix
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err = os.Chtimes(gz, old, old); err != nil {
		t.Fatal(err)
	}
	hub.action.Lock()
	go func() {
		_, err := s.DeleteArchivedForStorageSweep(ctx, from.ConversationID, time.Now().Add(-30*24*time.Hour))
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		hub.action.Unlock()
		t.Fatal("the delete waited for hub.action")
	}
	hub.action.Unlock()
	if !errors.Is(err, ErrCatalogActionBusy) {
		t.Fatalf("delete while hub.action is held = %v, want ErrCatalogActionBusy", err)
	}
	if _, statErr := os.Stat(gz); statErr != nil {
		t.Fatalf("the archived transcript was removed: %v", statErr)
	}
}
