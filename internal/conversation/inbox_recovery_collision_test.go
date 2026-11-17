package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildRecoveryHonorsInboxReservation(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	id, result := seam.NewOpaqueID(), seam.NewOpaqueID()
	wake := seam.WakeAdmission{WorkOriginID: id, Destination: target, CreatedAt: time.Now().UTC()}
	marker := &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: result}
	p := childPublicationProgress{Publication: seam.ChildResultPublication{Wake: wake}, Command: seam.WakeCreateCommand{InboxSourceRef: "child", InboxChildResult: marker, Input: seam.TextContent("result")}}
	producer := &WorkProducer{identity: seam.WorkProducerIdentity{PrincipalID: "principal"}}
	f := s.flight()
	f.mu.Lock()
	f.inboxSubmissions = map[seam.OpaqueID]*inboxSubmissionAttempt{id: {item: seam.InboxItem{ItemID: id, ConversationID: target.ConversationID}}}
	f.mu.Unlock()
	if err := s.recoverChildPublication(ctx, producer, &childState{}, seam.ChildResultObservation{ResultID: result}, p); err == nil {
		t.Fatal("recovery replaced reserved identity")
	}
	files := s.transcriptFiles
	files.mu.Lock()
	state, _, _, err := files.state(string(target.ConversationID))
	if err != nil {
		files.mu.Unlock()
		t.Fatal(err)
	}
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factInboxQueue {
			files.mu.Unlock()
			t.Fatal("recovery wrote queue before owning identity")
		}
	}
	files.mu.Unlock()
	f.mu.Lock()
	delete(f.inboxSubmissions, id)
	f.mu.Unlock()
	err = s.recoverChildPublication(ctx, producer, &childState{}, seam.ChildResultObservation{ResultID: result}, p)
	var review childPublicationReviewError
	if !errors.As(err, &review) {
		t.Fatalf("expected review hold: %v", err)
	}
	item, ok := s.ReadInboxItem(id)
	if !ok || item.State != seam.InboxStateFailed || item.ChildResult == nil || item.ChildResult.ResultID != result {
		t.Fatalf("review item: %+v", item)
	}
}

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
