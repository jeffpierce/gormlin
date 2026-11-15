package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildRefusalSameRootRetainsHighWaterAfterDeletion(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	h1, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := homes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s1, s2 := NewStore(h1, nil), NewStore(h2, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	producer, err := s1.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	firstOrigin, secondOrigin := seam.NewOpaqueID(), seam.NewOpaqueID()
	for _, origin := range []seam.OpaqueID{firstOrigin, secondOrigin} {
		if err := s1.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Destination: parent, Producer: identity}}); err != nil {
			t.Fatal(err)
		}
	}
	firstCommand := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: firstOrigin,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}}
	first, fresh, err := s1.settleChildResultCaptureRefusal(ctx, producer, firstCommand, admissionProtocol("fixture", "first refusal"))
	if err != nil || !fresh {
		t.Fatalf("first: %+v %v %v", first, fresh, err)
	}
	page, err := s1.ReadChildResultCaptureRefusals(ctx, seam.ChildResultCaptureRefusalRequest{ParentConversationID: parent.ConversationID})
	if err != nil || len(page.Refusals) != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
	if err = s1.settleChildJob(firstOrigin, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err = h1.Jobs.Delete(string(firstOrigin), "fixture"); err != nil {
		t.Fatal(err)
	}
	secondCommand := firstCommand
	secondCommand.CommandID, secondCommand.ChildWorkOriginID = seam.NewOpaqueID(), secondOrigin
	secondCommand.Source = seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}
	secondFact := first
	secondFact.RefusalID, secondFact.CommandID, secondFact.ChildWorkOriginID, secondFact.Source = seam.NewOpaqueID(), secondCommand.CommandID, secondOrigin, secondCommand.Source
	second, fresh, err := s2.persistCaptureRefusal(ctx, identity, secondCommand, secondFact)
	if err != nil || !fresh || second.Sequence <= page.ThroughSequence {
		t.Fatalf("second: %+v %v %v", second, fresh, err)
	}
	next, err := s2.ReadChildResultCaptureRefusals(ctx, seam.ChildResultCaptureRefusalRequest{ParentConversationID: parent.ConversationID, AfterSequence: page.ThroughSequence, CursorEpoch: page.CursorEpoch})
	if err != nil || len(next.Refusals) != 1 || next.Refusals[0].RefusalID != second.RefusalID {
		t.Fatalf("peer page: %+v %v", next, err)
	}
}
