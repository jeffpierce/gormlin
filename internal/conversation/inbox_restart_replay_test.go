package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxRestartReoffersProvenBatchOnce(t *testing.T) {
	ctx := context.Background()
	s, target, archived := rehomeFixture(t)
	identity := seam.WorkProducerIdentity{Kind: "heartbeat.occurrence", ResourceID: seam.NewOpaqueID(),
		PrincipalID: "sender", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: target, Destination: target, ExpectedConfigRevision: 1, InboxSourceRef: "original sender", Input: seam.TextContent("wake")})
	if err != nil {
		t.Fatal(err)
	}
	enqueue := func(id seam.OpaqueID) seam.InboxItem {
		t.Helper()
		item, err := s.SubmitInbox(ctx, localGateCommand(id))
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	inFlight, waiting, archivedItem := enqueue(target.ConversationID), enqueue(target.ConversationID), enqueue(archived.ConversationID)
	missing := waiting
	missing.ItemID, missing.ConversationID = seam.NewOpaqueID(), seam.NewOpaqueID()
	if err := s.transcriptFiles.AppendFact(ctx, string(missing.ConversationID), factInboxQueue, replayQueueLine(missing, &inboxReplay{Kind: "operator"})); err != nil {
		t.Fatal(err)
	}
	op := seam.NewOpaqueID()
	if ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, op, inFlight.ItemID); err != nil || !ok {
		t.Fatalf("reserve steer: %v %v", ok, err)
	}
	raw, err := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: op}, InboxItems: []seam.InboxItem{inFlight}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.transcriptFiles.AppendAdmission(ctx, string(target.ConversationID), string(op), 0, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.transcriptFiles.SettleUnfinishedAdmissions(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.transcriptFiles.moveToArchive(string(archived.ConversationID)); err != nil {
		t.Fatal(err)
	}
	files, err := NewTranscriptFiles(s.transcriptFiles.root)
	if err != nil {
		t.Fatal(err)
	}
	restart := func() {
		t.Helper()
		processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
		s.transcriptFiles = files
		if err := s.RestoreDurableInbox(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.RestoreDurableInbox(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restart()
	items, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 2 || items[0].ItemID != waiting.ItemID || items[1].ItemID != wake.WorkOriginID ||
		items[1].SourceRef != "original sender" || !items[1].CreatedAt.Equal(wake.CreatedAt) {
		t.Fatalf("expected one operator-first batch with original attribution: %+v %v", items, err)
	}
	if got, _ := s.ReadInboxItem(inFlight.ItemID); got.State != seam.InboxStateFailed || got.Cause != inboxDeliveryUnknown || got.OperationID != op {
		t.Fatalf("in-flight input: %+v", got)
	}
	if got, _ := s.ReadInboxItem(archivedItem.ItemID); got.State != seam.InboxStateFailed || got.Cause != "conversation_archived" {
		t.Fatalf("archived input: %+v", got)
	}
	if got, _ := s.ReadInboxItem(missing.ItemID); got.State != seam.InboxStateFailed || got.Cause != "conversation_missing" {
		t.Fatalf("orphaned input: %+v", got)
	}
	restart()
	items, err = s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 2 {
		t.Fatalf("second boot before claim: %+v %v", items, err)
	}
	if err := s.claimInboxStart(ctx, claimCommand(target, items), seam.NewOpaqueID()); err != nil {
		t.Fatal(err)
	}
	restart()
	items, err = s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 0 {
		t.Fatalf("boot after durable claim: %+v %v", items, err)
	}
}
