package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both callers pass the initial stop lookup before either is allowed to
// publish. They must observe the same first receipt, including its command.
func TestConcurrentUnadmittedChildStopsRetainFirstReceipt(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent-agent", HeadID: "parent-head", Generation: 1}
	child := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "child-agent", HeadID: "child-head", Generation: 1}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.NewOpaqueID()
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: origin, CommandID: "create", OperationID: "create-operation", ReceiptID: "create-receipt", Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
	if err := s.saveChildOrigin(childOriginRecord{Admission: admission}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error {
		entered <- struct{}{}
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		reply seam.ChildStopReply
		err   error
	}
	results := make(chan result, 2)
	for _, command := range []seam.OpaqueID{"stop-one", "stop-two"} {
		go func(id seam.OpaqueID) {
			reply, err := s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: id, ChildWorkOriginID: origin, ProducerRevision: 1})
			results <- result{reply, err}
		}(command)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("both stop callers did not reach the publication barrier")
		}
	}
	close(release)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.reply.Stop == nil || second.reply.Stop == nil {
		t.Fatalf("stop replies: %+v, %+v", first, second)
	}
	if first.reply.Disposition != "stopped" || second.reply.Disposition != "stopped" || *first.reply.Stop != *second.reply.Stop {
		t.Fatalf("concurrent stops did not retain one exact receipt: %+v, %+v", first.reply, second.reply)
	}
	replayed, err := s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop-retry", ChildWorkOriginID: origin, ProducerRevision: 1})
	if err != nil || replayed.Stop == nil || *replayed.Stop != *first.reply.Stop {
		t.Fatalf("stop replay did not retain the winning receipt: %+v, %v", replayed, err)
	}
}
