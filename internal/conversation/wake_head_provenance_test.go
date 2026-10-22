package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed turn advances the head before its goal wake is appended. The
// observed head remains provenance; the shared inbox owns the next live head.
func TestWakeWithPreviousHeadReachesCurrentInbox(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	route, err := f.store.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := f.store.NewWorkProducer(ctx, seam.WorkProducerIdentity{
		Kind: "synthetic.work", ResourceID: "previous-head-source", PrincipalID: f.owner.Endpoint.PrincipalID,
		StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID,
	}, func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	next := route.Target
	next.HeadID, next.Generation = seam.NewOpaqueID(), route.Target.Generation+1
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_heads SET head_id=?,generation=? WHERE conversation_id=?`, string(next.HeadID), next.Generation, string(next.ConversationID)); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	choice := catalogRouteChoice()
	wake, err := f.store.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: "previous-head-wake", ProducerRevision: 1,
		Source: route.Target, Destination: route.Target, RouteModel: &choice, ExpectedConfigRevision: choice.ConfigurationRevision, Input: seam.TextContent("Continue after the completed turn")})
	if err != nil {
		t.Fatalf("observed old head refused common inbox admission: %v", err)
	}
	if wake.Source != route.Target {
		t.Fatal("immutable source provenance was rewritten")
	}
	delivery, err := f.store.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	if err != nil {
		t.Fatal(err)
	}
	if delivery.Item.Send == nil || delivery.Item.Send.ConversationHeadID != next.HeadID || delivery.Item.Send.ExpectedConversationGeneration != next.Generation {
		t.Fatalf("pending input did not resolve current conversation head: %+v", delivery.Item.Send)
	}
}
