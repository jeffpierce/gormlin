package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginStuckClaim starts a claim over the items and marks it failed and
// unfinished: the "injected unresolved claim" the owners below must get past.
func beginStuckClaim(t *testing.T, s *Store, items []seam.InboxItem) *inboxClaimAttempt {
	t.Helper()
	f := s.flight()
	scope, flush := stateNotificationScope(context.Background())
	f.mu.Lock()
	a, err := s.beginInboxClaimLocked(scope, f, items, seam.NewOpaqueID(), "next_turn", 0)
	if err == nil {
		a.aborting = true
	}
	f.mu.Unlock()
	flush()
	if err != nil || a == nil {
		t.Fatalf("stuck claim: %v", err)
	}
	return a
}

func brokenTranscriptFiles(t *testing.T) *TranscriptFiles {
	t.Helper()
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	return &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
}

// A claim started while an earlier claim attempt is unresolved succeeds: the
// earlier one is undone in memory and its abort record is written afterwards.
func TestClaimSucceedsPastUnresolvedClaim(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	stuck := beginStuckClaim(t, s, items)
	op := seam.NewOpaqueID()
	if err := s.claimInboxStart(ctx, claimCommand(target, items), op); err != nil {
		t.Fatalf("claim refused for an unresolved claim: %v", err)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "preparing" || got.OperationID != op {
			t.Fatalf("claimed input: %+v", got)
		}
	}
	claimSettleWG.Wait()
	f := s.flight()
	f.mu.Lock()
	owed := inboxClaimOwesFacts(stuck)
	f.mu.Unlock()
	if owed || !stuck.ended {
		t.Fatalf("earlier claim record not completed: owed=%v ended=%v", owed, stuck.ended)
	}
}

// The person can remove their own queued message while its claim is unresolved,
// or while a claim is still being written, and a stale revision does not matter.
func TestRemoveQueuedMessageWhileClaimUnresolved(t *testing.T) {
	ctx := context.Background()
	for _, stuck := range []bool{true, false} {
		name := map[bool]string{true: "unresolved", false: "in_progress"}[stuck]
		t.Run(name, func(t *testing.T) {
			s, from, _ := rehomeFixture(t)
			item, err := s.SubmitInbox(ctx, localGateCommand(from.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			a := beginStuckClaim(t, s, []seam.InboxItem{item})
			if !stuck {
				f := s.flight()
				f.mu.Lock()
				a.aborting = false
				f.mu.Unlock()
			}
			removed, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID},
				ItemID: item.ItemID, ExpectedRevision: 99}, true)
			if err != nil || removed.State != seam.InboxStateRemoved {
				t.Fatalf("remove during a claim: %+v %v", removed, err)
			}
			claimSettleWG.Wait()
			if listed, _ := s.ListInbox(ctx, seam.AttachmentCoordinate{ConversationID: from.ConversationID}); len(listed) != 1 || listed[0].State != seam.InboxStateRemoved {
				t.Fatalf("inbox after remove: %+v", listed)
			}
		})
	}
}

// Once the model has the message, removing it says so plainly instead of
// citing a check.
func TestRemoveAlreadyHandedOnMessageSaysSo(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	item, err := s.SubmitInbox(ctx, localGateCommand(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.mu.Lock()
	f.inbox[item.ItemID].item.State = "preparing"
	f.mu.Unlock()
	_, err = s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID}, ItemID: item.ItemID, ExpectedRevision: item.Revision}, true)
	if err == nil || !strings.Contains(err.Error(), "already handed to the model") {
		t.Fatalf("remove of a handed-on message: %v", err)
	}
}

// A message queues from memory when its saved copy cannot be written.
func TestSubmitInboxQueuesWhenQueueLineCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	good := s.transcriptFiles
	s.transcriptFiles = brokenTranscriptFiles(t)
	item, err := s.SubmitInbox(ctx, localGateCommand(from.ConversationID))
	s.transcriptFiles = good
	if err != nil {
		t.Fatalf("message refused because its saved copy failed: %v", err)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.State != "pending" {
		t.Fatalf("queued message: %+v", got)
	}
	f := s.flight()
	f.mu.Lock()
	pending := len(f.inboxSubmissions)
	f.mu.Unlock()
	if pending != 0 {
		t.Fatalf("a failed write left %d unresolved submissions", pending)
	}
}

// A failed claim exposes no input. The next boundary can claim it once storage returns.
func TestClaimWaitsWhenItsRecordCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	good := s.transcriptFiles
	s.transcriptFiles = brokenTranscriptFiles(t)
	err := s.claimInboxStart(ctx, claimCommand(target, items), seam.NewOpaqueID())
	claimSettleWG.Wait()
	s.transcriptFiles = good
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "inbox_claim_write_failed" {
		t.Fatalf("failed claim: %v", err)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" || got.OperationID != "" {
			t.Fatalf("unwritten claim exposed input: %+v", got)
		}
	}
	op := seam.NewOpaqueID()
	if err = s.claimInboxStart(ctx, claimCommand(target, items), op); err != nil {
		t.Fatalf("claim after storage recovered: %v", err)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "preparing" || got.OperationID != op {
			t.Fatalf("recovered claim: %+v", got)
		}
	}
}
