package conversation

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func observeEnds(s *Store) <-chan seam.OpaqueID {
	ended := make(chan seam.OpaqueID, 8)
	s.SetConversationEndObserver(func(id seam.OpaqueID) { ended <- id })
	return ended
}

func wantEnd(t *testing.T, ended <-chan seam.OpaqueID, id seam.OpaqueID) {
	t.Helper()
	select {
	case got := <-ended:
		if got != id {
			t.Fatalf("ended %s, want %s", got, id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the conversation was not reported")
	}
	if len(ended) != 0 {
		t.Fatal("the end was reported twice")
	}
}

// An archive or delete made while a reply is running, by a person or by that
// reply itself, reports the end only once the reply has finished.
func TestConversationEndIsReportedWhenTheRunningReplyEnds(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		for _, by := range []string{"operator", "agent"} {
			t.Run(action+"_by_"+by, func(t *testing.T) {
				ctx := context.Background()
				s, from, _ := rehomeFixture(t)
				ended := observeEnds(s)
				running := string(seam.NewOpaqueID())
				if err := admitDispatchIntent(dispatchIntent{OperationID: running, ConversationID: string(from.ConversationID), State: "accepted", Active: true, AcceptedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, running); journal.mu.Unlock() })
				cmd := seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: by}
				if by == "agent" {
					cmd.ActingOperationID = seam.OpaqueID(running)
				}
				apply := s.ArchiveConversation
				if action == "delete" {
					apply = s.DeleteConversation
				}
				done := make(chan error, 1)
				go func() { _, err := apply(ctx, cmd); done <- err }()
				select {
				case <-ended:
					t.Fatal("the end was reported while the reply was still running")
				case <-time.After(150 * time.Millisecond):
				}
				updateDispatchIntent(running, func(d *dispatchIntent) { d.Active = false })
				wantEnd(t, ended, from.ConversationID)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestConversationEndIsReportedByTheStorageSweep(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	ended := observeEnds(s)
	if _, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	wantEnd(t, ended, from.ConversationID)
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(mustArchivePath(t, files, string(from.ConversationID))+gzSuffix, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteArchivedForStorageSweep(ctx, from.ConversationID, time.Now().Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	wantEnd(t, ended, from.ConversationID)
}
