package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A restart offers every queued input with no settle line again, operator
// first and in arrival order, with its original attribution: also one that
// was being delivered and one that was claimed, since neither was delivered.
// A delivered one is settled and stays delivered.
func TestInboxRestartReoffersProvenBatchOnce(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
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
	inFlight, waiting := enqueue(target.ConversationID), enqueue(target.ConversationID)
	if _, ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, seam.NewOpaqueID(), inFlight.ItemID); err != nil || !ok {
		t.Fatalf("reserve steer: %v %v", ok, err)
	}
	files, err := NewTranscriptFiles(s.transcriptFiles.root)
	if err != nil {
		t.Fatal(err)
	}
	restart := func() []seam.InboxItem {
		t.Helper()
		processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
		s.transcriptFiles = files
		for range 2 {
			if err := s.RestoreDurableInbox(ctx); err != nil {
				t.Fatal(err)
			}
		}
		items, err := s.PrepareInboxStart(ctx, target.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	items := restart()
	if len(items) != 3 || items[0].ItemID != inFlight.ItemID || items[1].ItemID != waiting.ItemID || items[2].ItemID != wake.WorkOriginID ||
		items[2].SourceRef != "original sender" || !items[2].CreatedAt.Equal(wake.CreatedAt) {
		t.Fatalf("expected one operator-first batch with original attribution: %+v", items)
	}
	if items = restart(); len(items) != 3 {
		t.Fatalf("second boot before claim: %+v", items)
	}
	if err := s.claimInboxStart(ctx, claimCommand(target, items), seam.NewOpaqueID()); err != nil {
		t.Fatal(err)
	}
	if items = restart(); len(items) != 3 {
		t.Fatalf("boot after a claim that was never delivered: %+v", items)
	}
	op := seam.NewOpaqueID()
	if err := s.claimInboxStart(ctx, claimCommand(target, items), op); err != nil {
		t.Fatal(err)
	}
	ids := inboxIDsOf(items)
	if err := s.settleInboxClaimAdmission(ctx, ids, op, true); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInbox(ctx, ids, op, seam.InboxStateDelivered, ""); err != nil {
		t.Fatal(err)
	}
	if items = restart(); len(items) != 0 {
		t.Fatalf("boot after delivery: %+v", items)
	}
}

func inboxIDsOf(items []seam.InboxItem) []seam.OpaqueID {
	ids := make([]seam.OpaqueID, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ItemID)
	}
	return ids
}
