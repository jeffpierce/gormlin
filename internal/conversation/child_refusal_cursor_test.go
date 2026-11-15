package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type refusalTestSink struct{ scopes []string }

func (s *refusalTestSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic == seam.StateTopicCaptureRefusals {
		s.scopes = append(s.scopes, scope)
	}
}

func TestChildRefusalCursorSurvivesDroppedChild(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	_, err = store.children()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { childStates.mu.Lock(); delete(childStates.byStore, store); childStates.mu.Unlock() })
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	producer, err := store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	newOrigin := func() seam.OpaqueID {
		id := seam.NewOpaqueID()
		if err := store.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: id, Destination: parent, Producer: identity}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := newOrigin(), newOrigin()
	command := func(origin seam.OpaqueID) seam.ChildResultCaptureCommand {
		return seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin,
			Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}}
	}
	sink := &refusalTestSink{}
	oldSink := stateSink.Load()
	stateSink.Store(&stateSinkBox{sink: sink})
	t.Cleanup(func() { stateSink.Store(oldSink) })
	cause := admissionProtocol("fixture", "fixture refusal")
	firstCommand := command(first)
	initial, fresh, err := store.settleChildResultCaptureRefusal(ctx, producer, firstCommand, cause)
	if err != nil || !fresh {
		t.Fatalf("first refusal: fresh=%v err=%v", fresh, err)
	}
	replay, fresh, err := store.settleChildResultCaptureRefusal(ctx, producer, firstCommand, cause)
	if err != nil || fresh || replay.RefusalID != initial.RefusalID {
		t.Fatalf("replay: %+v fresh=%v err=%v", replay, fresh, err)
	}
	page, err := store.ReadChildResultCaptureRefusals(ctx, seam.ChildResultCaptureRefusalRequest{ParentConversationID: parent.ConversationID, Limit: 1})
	if err != nil || len(page.Refusals) != 1 {
		t.Fatalf("first page: %+v err=%v", page, err)
	}
	store.settleChildJob(first, "done", "")
	if err = h.Jobs.Delete(string(first), "fixture"); err != nil {
		t.Fatal(err)
	}
	if err = store.JobDropped(string(first), true); err != nil {
		t.Fatal(err)
	}
	if len(sink.scopes) != 2 || sink.scopes[1] != string(parent.ConversationID) {
		t.Fatalf("drop notification: %v", sink.scopes)
	}
	later, fresh, err := store.settleChildResultCaptureRefusal(ctx, producer, command(second), cause)
	if err != nil || !fresh || later.Sequence <= page.ThroughSequence {
		t.Fatalf("later refusal: %+v fresh=%v err=%v", later, fresh, err)
	}
	next, err := store.ReadChildResultCaptureRefusals(ctx, seam.ChildResultCaptureRefusalRequest{ParentConversationID: parent.ConversationID, AfterSequence: page.ThroughSequence, CursorEpoch: page.CursorEpoch, Limit: 1})
	if err != nil || len(next.Refusals) != 1 || next.Refusals[0].RefusalID != later.RefusalID || next.HasMore {
		t.Fatalf("next page: %+v err=%v", next, err)
	}
}
