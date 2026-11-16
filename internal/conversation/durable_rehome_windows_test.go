//go:build windows

package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// The successor queue can be saved before settling the predecessor. A real
// Windows sharing violation at that second write, made by the commit's own
// move of pending input, must leave one live pending item on the predecessor,
// and a retry must reconcile the retained copies. Input sent after the commit
// is refused by the predecessor, so the item is queued before the commit.
func TestDurableRehomePredecessorWriteFailureOnWindows(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	rollID := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: rollID, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: rollID, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	hub.mu.Lock()
	hub.rollovers[rollID] = &rolloverRecord{view: view, start: start}
	hub.rolloverOrder = append(hub.rolloverOrder, rollID)
	hub.mu.Unlock()
	item, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: from.ConversationID},
		ItemID: seam.NewOpaqueID(), Content: seam.TextContent("saved input"), Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := s.transcriptFiles.path(string(from.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	committed, moveErr := s.CommitContextRollover(ctx, rollID)
	if err = windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if moveErr == nil || committed.Phase != "committed" || committed.Successor == nil {
		t.Fatalf("predecessor settlement failure: rollover=%+v err=%v", committed, moveErr)
	}
	to := *committed.Successor
	var moved int
	actual, found := s.ReadInboxItem(item.ItemID)
	if !found || actual.ConversationID != from.ConversationID || actual.State != "pending" {
		t.Fatalf("live item after failure: %+v", actual)
	}
	// The already-written successor fact is retained as delivery-unknown after
	// a crash; committed lineage must choose that exact copy in either scan order.
	successor, err := s.transcriptFiles.unclaimedInConversation(ctx, string(to.ConversationID))
	if err != nil || len(successor) != 1 || successor[0].ItemID != item.ItemID || successor[0].State != seam.InboxStateFailed {
		t.Fatalf("partial successor evidence: %+v %v", successor, err)
	}
	predecessor, err := s.transcriptFiles.unclaimedInConversation(ctx, string(from.ConversationID))
	if err != nil || len(predecessor) != 1 {
		t.Fatalf("partial predecessor evidence: %+v %v", predecessor, err)
	}
	for _, copies := range [][]seam.InboxItem{{predecessor[0], successor[0]}, {successor[0], predecessor[0]}} {
		selected, selectErr := s.reconcileRestoredInbox(ctx, copies)
		if selectErr != nil || len(selected) != 1 || selected[0].ConversationID != to.ConversationID {
			t.Fatalf("committed successor selection: %+v %v", selected, selectErr)
		}
	}
	previousFlight := processFlight
	previousHub := hub
	t.Cleanup(func() { hub = previousHub })
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	hub = &contextHub{}
	reopened := NewStore(s.homes, nil)
	if err = reopened.EnableTranscriptFiles(s.transcriptFiles.root); err != nil {
		t.Fatal(err)
	}
	if err = reopened.RestoreDurableInbox(ctx); err != nil {
		t.Fatal(err)
	}
	restored, found := reopened.ReadInboxItem(item.ItemID)
	if !found || restored.ConversationID != to.ConversationID || restored.State != seam.InboxStateFailed {
		t.Fatalf("reopened review item: %+v found=%v", restored, found)
	}
	processFlight = previousFlight
	if moved, err = s.MovePendingInbox(from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("retry: moved=%d err=%v", moved, err)
	}
	old, err := reopened.transcriptFiles.unclaimedInConversation(ctx, string(from.ConversationID))
	if err != nil || len(old) != 0 {
		t.Fatalf("old facts after retry: %+v %v", old, err)
	}
	successor, err = reopened.transcriptFiles.unclaimedInConversation(ctx, string(to.ConversationID))
	if err != nil || len(successor) != 1 || successor[0].ItemID != item.ItemID {
		t.Fatalf("successor facts after retry: %+v %v", successor, err)
	}
}
