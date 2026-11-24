package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStartupChatRestoresBeforeFullPublish(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	normal.Journal = &startupChatJournal{sequence: 57}
	early := Deps{Conversations: &startupChatStore{}, Journal: &startupChatJournal{sequence: 23},
		Endpoint: &seam.SurfaceEndpoint{EndpointID: normal.Endpoint.EndpointID}, Lanes: lanes}
	painted := make(chan seam.OpaqueID, 1)
	early.ChatFirstPaint = func(id seam.OpaqueID, _ map[string]any) { painted <- id }
	gate := AttachStartup(page, StartupDeps{Chat: &early})
	defer gate.Close()
	// Changes to the composition's copy must not revise the admitted snapshot.
	early.Endpoint.EndpointID = "mutated"
	early.Journal = nil
	early.ChatFirstPaint = nil

	attachment := seam.AttachmentCoordinate{ConversationID: "conv"}
	lanes.BeginReversibleClose()
	gate.BeginReversibleClose()
	page.invoke("query", rawEnvelope(t, SchemaConversationHydrate, "closing", seam.ConversationHydrateRequest{AttachmentCoordinate: attachment}))
	if got := waitReply(t, page, "closing"); got.Payload["code"] != string(seam.CodeCancelled) {
		t.Fatalf("early chat did not respect close: %#v", got)
	}
	lanes.ResumeAfterDeclinedClose()
	gate.ResumeAfterDeclinedClose()
	page.invoke("query", catalogEnvelope(t, "catalog", ""))
	for _, request := range []struct {
		kind, schema, correlation string
		body                      any
	}{
		{"query", SchemaConversationWindowState, "window-read", struct{}{}},
		{"command", SchemaConversationWindowState, "window-write", seam.WindowConversationStateCommand{}},
		{"command", SchemaConversationResume, "resume", seam.ResumeConversationCommand{ConversationID: "conv"}},
		{"command", SchemaConversationDetach, "detach", seam.DetachConversationCommand{AttachmentID: "att"}},
		{"query", SchemaConversationHydrate, "hydrate", seam.ConversationHydrateRequest{AttachmentCoordinate: attachment}},
		{"query", SchemaConversationHistory, "history", seam.ConversationHistoryRequest{ConversationID: "conv", OlderCursor: "older"}},
		{"query", SchemaConversationFrames, "frames", seam.ConversationFramesRequest{}},
		{"command", SchemaConversationAck, "ack", seam.ConversationAckRequest{ThroughSequence: 23}},
		{"command", SchemaUIEvent, "paint", seam.UIEvent{Level: seam.UIEventInfo, Event: chatFirstPaintEvent, Surface: seam.UISurfaceChat, ConversationID: "conv"}},
	} {
		page.invoke(request.kind, rawEnvelope(t, request.schema, request.correlation, request.body))
		if got := waitReply(t, page, request.correlation); got.Schema != request.schema {
			t.Fatalf("%s gave %#v", request.correlation, got)
		}
	}
	select {
	case id := <-painted:
		if id != "conv" {
			t.Fatalf("paint hook saw %s", id)
		}
	default:
		t.Fatal("first paint acknowledged without calling startup hook")
	}
	for _, correlation := range []string{"window-read", "window-write"} {
		reply, _ := replyFor(t, page, correlation)
		state, _ := reply.Payload["window_state"].(map[string]any)
		if state["window_id"] != string(normal.Endpoint.EndpointID) {
			t.Fatalf("%s used wrong endpoint: %#v", correlation, reply)
		}
	}
	if reply, _ := replyFor(t, page, "hydrate"); reply.Payload["snapshot_sequence"] != float64(23) {
		t.Fatalf("early chat did not use captured journal: %#v", reply)
	}
	page.invoke("query", rawEnvelope(t, SchemaConversationHydrate, "stale", seam.ConversationHydrateRequest{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "stale"}}))
	if got := waitReply(t, page, "stale"); got.Schema != SchemaBridgeError || got.Payload["code"] != string(seam.CodeAttachmentStale) {
		t.Fatalf("early hydration lost the typed failure: %#v", got)
	}
	page.invoke("command", rawEnvelope(t, SchemaConversationStop, "stop", seam.ConversationStopRequest{ConversationID: "conv"}))
	if got := waitReply(t, page, "stop"); got.Payload["outcome"] != string(seam.CancelNotFound) {
		t.Fatalf("startup Stop did not return its ordinary empty result: %#v", got)
	}
	page.invoke("command", rawEnvelope(t, SchemaInboxSubmit, "send-now", map[string]any{"mode": "interrupt", "text": "now"}))
	if got := waitReply(t, page, "send-now"); got.Payload["cause_type"] != string(seam.RefusalStartupIncomplete) {
		t.Fatalf("send now entered the partial host: %#v", got)
	}
	if _, delivered := replyFor(t, page, "catalog"); delivered || gate.Depth() != 1 {
		t.Fatalf("only the catalog should still be queued, delivered=%t depth=%d", delivered, gate.Depth())
	}
	if router, err := gate.Publish(normal); err != nil || router != gate.OutboundRouter() {
		t.Fatalf("Publish changed the router or failed: %v", err)
	}
	waitReply(t, page, "catalog")
	page.invoke("query", rawEnvelope(t, SchemaConversationHydrate, "full", seam.ConversationHydrateRequest{AttachmentCoordinate: attachment}))
	if got := waitReply(t, page, "full"); got.Payload["snapshot_sequence"] != float64(57) || page.registrations != 1 {
		t.Fatalf("normal owners did not take precedence on the same page handler: %#v", got)
	}
}

type startupChatStore struct{ startupConversationsStub }

func (s *startupChatStore) BindPrimaryConversationWindow(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	return s.ReadWindowConversationState(ctx, endpoint)
}

func (*startupChatStore) ReadWindowConversationState(_ context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	return seam.WindowConversationState{WindowID: endpoint.EndpointID}, nil
}

func (s *startupChatStore) SetWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint, _ seam.WindowConversationStateCommand) (seam.WindowConversationStateReceipt, error) {
	state, err := s.ReadWindowConversationState(ctx, endpoint)
	return seam.WindowConversationStateReceipt{State: state}, err
}

type startupChatJournal struct {
	startupJournalStub
	sequence int64
}

func (j *startupChatJournal) HydrateConversation(_ context.Context, request seam.ConversationHydrateRequest) (seam.ConversationHydration, error) {
	if request.ConversationID == "stale" {
		return seam.ConversationHydration{}, seam.TypedError{Code: seam.CodeAttachmentStale, Message: "stale attachment"}
	}
	return seam.ConversationHydration{SnapshotSequence: j.sequence}, nil
}

func (*startupChatJournal) ReadConversationHistory(_ context.Context, request seam.ConversationHistoryRequest) (seam.ConversationHistoryPage, error) {
	return seam.ConversationHistoryPage{OlderCursor: request.OlderCursor}, nil
}
