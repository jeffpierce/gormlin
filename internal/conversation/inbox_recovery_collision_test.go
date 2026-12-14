package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A message this process is submitting is live work: the start-up settling of
// leftover messages leaves it alone, in memory and in the inbox queue log.
func TestDurableInboxRestoreLeavesLiveSubmissionAlone(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	item := seam.InboxItem{ItemID: id, ConversationID: target.ConversationID, Origin: "operator", State: seam.InboxStatePending, Content: seam.TextContent("saved"), CreatedAt: time.Now().UTC()}
	if err := s.appendQueueLog(item, &inboxReplay{Kind: "operator"}); err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.queueMu.Lock()
	f.queues = nil // the log is read again, as a new process reads it
	f.queueMu.Unlock()
	f.mu.Lock()
	f.inboxSubmissions = map[seam.OpaqueID]*inboxSubmissionAttempt{id: {item: item}}
	f.mu.Unlock()
	if err := s.RestoreDurableInbox(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.ReadInboxItem(id); ok {
		t.Fatal("start-up settling replaced the live submission")
	}
	if !queueLogOpen(t, s, id) {
		t.Fatal("live submission's queue line was settled")
	}
}
