package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHeartbeatOccurrenceWithoutSavedRouteUsesOneInboxItem(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	route, err := f.store.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := f.store.NewWorkProducer(ctx, seam.WorkProducerIdentity{
		Kind: "heartbeat.occurrence", ResourceID: "occurrence-under-test", PrincipalID: f.owner.Endpoint.PrincipalID,
		StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID,
	}, func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := f.store.AdmitWake(ctx, producer, seam.WakeCreateCommand{
		CommandID: "route-free-heartbeat", ProducerRevision: 1, Source: route.Target, Destination: route.Target,
		ExpectedConfigRevision: 1, Input: seam.TextContent("scheduled input"),
	})
	if err != nil {
		t.Fatalf("route-free heartbeat was blocked before the common inbox could resolve choice: %v", err)
	}
	delivery, err := f.store.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	if err != nil || delivery.Item.State != "pending" || delivery.Accepted != nil {
		t.Fatalf("scheduled input did not enter the ordinary pending inbox: %+v err=%v", delivery.Item, err)
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var inboxItems, queuedFrames, standaloneInvocations int
	if err = read.QueryRow(ctx, `SELECT count(*) FROM conversation_inbox WHERE item_id=?`, delivery.Item.ItemID).Scan(&inboxItems); err != nil {
		t.Fatal(err)
	}
	if err = read.QueryRow(ctx, `SELECT count(*) FROM conversation_frames WHERE operation_id=? AND event_key='work.queued'`, wake.OperationID).Scan(&queuedFrames); err != nil {
		t.Fatal(err)
	}
	if err = read.QueryRow(ctx, `SELECT count(*) FROM work_invocations WHERE work_origin_id=?`, wake.WorkOriginID).Scan(&standaloneInvocations); err != nil {
		t.Fatal(err)
	}
	if inboxItems != 1 || queuedFrames != 1 || standaloneInvocations != 0 {
		t.Fatalf("expected one inbox admission, not a provider invocation: inbox=%d queued=%d invocations=%d", inboxItems, queuedFrames, standaloneInvocations)
	}
}
