package message

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxAcceptedErrorStore struct {
	*pendingWorkTestStore
	seam.InboxStore
	item     seam.InboxItem
	finishes atomic.Int32
}

type inboxAcceptedTestHold struct{}

func (*inboxAcceptedTestHold) BindOperation(seam.OpaqueID) error      { return nil }
func (*inboxAcceptedTestHold) MarkPossibleEffect(seam.OpaqueID) error { return nil }
func (*inboxAcceptedTestHold) ReleaseBeforeEffect() error             { return nil }
func (*inboxAcceptedTestHold) MarkUncertain(seam.OpaqueID) error      { return nil }
func (*inboxAcceptedTestHold) TransferAccepted(seam.OpaqueID) error   { return nil }

type inboxAcceptedTestReservation struct{}

func (*inboxAcceptedTestReservation) BindOperation(seam.OpaqueID) error      { return nil }
func (*inboxAcceptedTestReservation) MarkPossibleEffect(seam.OpaqueID) error { return nil }
func (*inboxAcceptedTestReservation) EffectState(seam.OpaqueID) string       { return "possible_effect" }
func (*inboxAcceptedTestReservation) Finish(bool)                            {}

func (*inboxAcceptedErrorStore) ReserveInboxStart(ctx context.Context, _ seam.SendCommand) (context.Context, seam.InboxStartHold, error) {
	return ctx, &inboxAcceptedTestHold{}, nil
}
func (*inboxAcceptedErrorStore) ReserveMessageCommand(ctx context.Context, _ seam.SendCommand) (context.Context, seam.MessageCommandReservation, error) {
	return ctx, &inboxAcceptedTestReservation{}, nil
}

func (s *inboxAcceptedErrorStore) PrepareInboxStart(context.Context, seam.OpaqueID) ([]seam.InboxItem, error) {
	return []seam.InboxItem{s.item}, nil
}

func (s *inboxAcceptedErrorStore) FinishInbox(context.Context, []seam.OpaqueID, seam.OpaqueID, seam.InboxState, string) error {
	s.finishes.Add(1)
	return nil
}

func (*inboxAcceptedErrorStore) BindInboxAttempt(context.Context, []seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) error {
	return nil
}

type inboxAcceptedErrorJournal struct{ *boundedFrameJournal }

func (j *inboxAcceptedErrorJournal) AppendFrame(ctx context.Context, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	if frame.SchemaVersion == seam.SchemaAccepted {
		return frame, errors.New("synthetic accepted-frame delivery failure")
	}
	return j.boundedFrameJournal.AppendFrame(ctx, frame)
}

func TestInboxAcceptedDeliveryErrorDoesNotFailBatch(t *testing.T) {
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	base := &pendingWorkTestStore{newFakeStore()}
	base.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	command := newTestCommand(conversationID, headID, 1)
	store := &inboxAcceptedErrorStore{pendingWorkTestStore: base,
		item: seam.InboxItem{ItemID: seam.NewOpaqueID(), ConversationID: conversationID, Origin: "operator", State: seam.InboxStatePending, Content: command.Input, Send: &command}}
	adapter := &fakeAdapter{bindingID: testBindingID, started: make(chan struct{}), release: make(chan struct{}), behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
	}}
	a := New(Config{Adapters: map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter}, Resolvers: map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credential"}}, Catalog: Catalog{testBindingID: testBinding()}, Store: store, Journal: &inboxAcceptedErrorJournal{&boundedFrameJournal{}}, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionString("test-revision")})
	t.Cleanup(a.Close)
	coord := seam.AttachmentCoordinate{ConversationID: conversationID, Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, AttachmentID: "attachment", AttachmentRevision: 1}
	a.startInboxTurn(coord)
	if count := store.finishes.Load(); count != 0 {
		t.Fatalf("accepted batch was marked finished %d times after sink error", count)
	}
}
