package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalControlHistoryReconstructsOnlyDeliveredOrUncertainToolRoundFacts(t *testing.T) {
	direct := seam.GoalControlEvent{Kind: seam.GoalControlResumed, GoalID: "goal", DecisionID: "resume",
		InboxItemIDs: []seam.OpaqueID{"delivered"}, Admission: &seam.GoalContinuationAdmission{OperationID: "op-delivered"}}
	reader := &historyControlReader{direct: map[seam.OpaqueID][]seam.GoalControlEvent{"op-delivered": {direct}}, items: []seam.GoalControlEvent{
		direct,
		{Kind: seam.GoalControlResumed, GoalID: "goal", DecisionID: "uncertain", InboxItemIDs: []seam.OpaqueID{"uncertain"}},
		{Kind: seam.GoalControlResumed, GoalID: "goal", DecisionID: "preparing", InboxItemIDs: []seam.OpaqueID{"preparing"}},
		{Kind: seam.GoalControlResumed, GoalID: "goal", DecisionID: "no-effect", InboxItemIDs: []seam.OpaqueID{"no-effect"}},
	}}
	store := &historyInboxStore{items: []seam.InboxItem{
		{ItemID: "delivered", ConversationID: "conversation", OperationID: "op-delivered", Boundary: "tool_round", State: "delivered"},
		{ItemID: "uncertain", ConversationID: "conversation", OperationID: "op-uncertain", Boundary: "tool_round", State: "failed", Cause: "provider_handoff_unconfirmed"},
		{ItemID: "preparing", ConversationID: "conversation", OperationID: "op-preparing", Boundary: "tool_round", State: "preparing"},
		{ItemID: "no-effect", ConversationID: "conversation", OperationID: "op-no-effect", Boundary: "tool_round", State: "failed", Cause: "no_effect"},
	}}
	a := &Authority{goalContinuations: reader, store: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cmd := seam.SendCommand{Envelope: seam.Envelope{OperationID: "current", TraceID: "trace"}, ConversationID: "conversation",
		Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{
			Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}, ConversationID: "conversation"}}}
	history := seam.Transcript{Entries: []seam.TranscriptEntry{
		{OperationID: "op-delivered"}, {OperationID: "op-uncertain"}, {OperationID: "op-preparing"}, {OperationID: "op-no-effect"},
	}}
	got, err := a.goalControlHistory(context.Background(), history, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["op-delivered"]) != 1 || got["op-delivered"][0].Delivery == nil ||
		got["op-delivered"][0].Delivery.State != "delivered" || got["op-delivered"][0].Admission == nil {
		t.Fatalf("saved admission was not retained and enriched: %#v", got["op-delivered"])
	}
	if len(got["op-uncertain"]) != 1 || got["op-uncertain"][0].Delivery == nil ||
		got["op-uncertain"][0].Delivery.State != "delivery_unconfirmed" || got["op-uncertain"][0].Delivery.Cause != "provider_handoff_unconfirmed" {
		t.Fatalf("uncertain handoff was not represented honestly: %#v", got["op-uncertain"])
	}
	if len(got["op-preparing"]) != 0 || len(got["op-no-effect"]) != 0 || len(reader.requestedItems) != 2 {
		t.Fatalf("non-delivered items leaked into history: preparing=%#v no-effect=%#v queried=%#v", got["op-preparing"], got["op-no-effect"], reader.requestedItems)
	}
}

func TestGoalControlHistoryAcceptsNilReaderMapAndDeduplicatesTranscriptOperations(t *testing.T) {
	reader := &historyControlReader{nilOperationMap: true, items: []seam.GoalControlEvent{{
		Kind: seam.GoalControlResumed, GoalID: "goal", DecisionID: "resume",
		InboxItemIDs: []seam.OpaqueID{"delivered"},
	}}}
	store := &historyInboxStore{items: []seam.InboxItem{{ItemID: "delivered", ConversationID: "conversation",
		OperationID: "op", Boundary: "tool_round", State: "delivered"}}}
	a := &Authority{goalContinuations: reader, store: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cmd := seam.SendCommand{ConversationID: "conversation", Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}, ConversationID: "conversation"}}}
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{OperationID: "op"}, {OperationID: "op"}}}
	got, err := a.goalControlHistory(context.Background(), history, cmd)
	if err != nil || len(got["op"]) != 1 || got["op"][0].DecisionID != "resume" {
		t.Fatalf("nil operation map or duplicate transcript row corrupted reconstructed history: events=%#v err=%v", got, err)
	}
}

type historyControlReader struct {
	seam.GoalContinuationAuthority
	seam.GoalControlEventAuthority
	direct          map[seam.OpaqueID][]seam.GoalControlEvent
	items           []seam.GoalControlEvent
	requestedItems  []seam.OpaqueID
	nilOperationMap bool
}

func (r *historyControlReader) GoalControlEventsForOperations(_ context.Context, ids []seam.OpaqueID) (map[seam.OpaqueID][]seam.GoalControlEvent, error) {
	if r.nilOperationMap {
		return nil, nil
	}
	out := map[seam.OpaqueID][]seam.GoalControlEvent{}
	for _, id := range ids {
		out[id] = append([]seam.GoalControlEvent(nil), r.direct[id]...)
	}
	return out, nil
}

func (r *historyControlReader) GoalControlEventsForInboxItems(_ context.Context, ids []seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	r.requestedItems = append([]seam.OpaqueID(nil), ids...)
	return append([]seam.GoalControlEvent(nil), r.items...), nil
}

type historyInboxStore struct {
	seam.MessageStore
	seam.InboxStore
	items []seam.InboxItem
}

func (s *historyInboxStore) ListInbox(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	if coord.Endpoint.PrincipalID != "principal" || coord.ConversationID != "conversation" {
		return nil, errors.New("wrong conversation coordinate")
	}
	return append([]seam.InboxItem(nil), s.items...), nil
}
