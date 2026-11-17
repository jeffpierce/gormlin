package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A message this process is submitting is live work: the start-up settling of
// leftover messages leaves it alone, in memory and in its transcript.
func TestDurableInboxRestoreLeavesLiveSubmissionAlone(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	item := seam.InboxItem{ItemID: id, ConversationID: target.ConversationID, Origin: "operator", State: seam.InboxStatePending, Content: seam.TextContent("saved"), CreatedAt: time.Now().UTC()}
	if err := appendInboxQueuedContext(ctx, s.transcriptFiles, item); err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.mu.Lock()
	f.inboxSubmissions = map[seam.OpaqueID]*inboxSubmissionAttempt{id: {item: item}}
	f.mu.Unlock()
	if err := s.RestoreDurableInbox(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.ReadInboxItem(id); ok {
		t.Fatal("start-up settling replaced the live submission")
	}
	left, err := s.transcriptFiles.unclaimedInConversation(ctx, string(target.ConversationID))
	if err != nil || len(left) != 1 || left[0].ItemID != id {
		t.Fatalf("live submission's queue line was settled: %+v %v", left, err)
	}
}
