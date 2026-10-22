package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxProvenanceUsesEachCanonicalOriginAndLeavesHumanJSONVerbatim(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	route, err := f.store.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identity := seam.WorkProducerIdentity{Kind: "heartbeat.occurrence", ResourceID: "actual-host-resource", PrincipalID: f.owner.Endpoint.PrincipalID,
		StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID}
	producer, err := f.store.NewWorkProducer(ctx, identity, func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	body := seam.TextContent(`{"schema_version":"gormlin.review.run-feedback-input.v1","feedback":"literal JSON"}`)
	wake, err := f.store.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: route.Target, Destination: route.Target, ExpectedConfigRevision: 1, Input: body})
	if err != nil {
		t.Fatal(err)
	}
	human, err := f.store.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: f.owner, ItemID: seam.NewOpaqueID(), Content: body, Mode: "accumulate"})
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.store.ListInbox(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	var hostItem, humanItem *seam.InboxItem
	for index := range items {
		if items[index].ItemID == wake.WorkOriginID {
			hostItem = &items[index]
		}
		if items[index].ItemID == human.ItemID {
			humanItem = &items[index]
		}
	}
	if hostItem == nil || hostItem.Provenance == nil || hostItem.Provenance.ProducerKind != identity.Kind || hostItem.Provenance.ProducerResourceID != identity.ResourceID ||
		hostItem.Provenance.WorkOriginID != wake.WorkOriginID || hostItem.Provenance.PrincipalID != identity.PrincipalID {
		t.Fatalf("canonical per-item origin lost: %+v", hostItem)
	}
	if humanItem == nil || humanItem.Provenance != nil || humanItem.Content.Blocks[0].Text != body.Blocks[0].Text || hostItem.Content.Blocks[0].Text != body.Blocks[0].Text {
		t.Fatal("equal text borrowed another item's provenance or changed its content")
	}
	links := []seam.WorkingTurnControlLink{{InboxItemID: human.ItemID, InboxBlockStart: 0, InboxBlockCount: 1}, {InboxItemID: wake.WorkOriginID, InboxBlockStart: 1, InboxBlockCount: 1}}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = hydrateInboxLinksTx(ctx, read, links)
	read.Close()
	if err != nil || links[0].InboxProvenance != nil || links[1].InboxProvenance == nil || links[1].InboxProvenance.WorkOriginID != wake.WorkOriginID {
		t.Fatalf("mixed batch did not retain per-item provenance: %+v %v", links, err)
	}
	turn := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnUser, Content: body, ControlLinks: links}
	_, raw, firstDigest, err := workingTurnPayload(turn)
	if err != nil {
		t.Fatal(err)
	}
	turn.ControlLinks[1].InboxProvenance = &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman, ProducerKind: "page-claimed"}
	_, _, claimedDigest, err := workingTurnPayload(turn)
	var stored []seam.WorkingTurnControlLink
	if err != nil || json.Unmarshal(raw, &stored) != nil || firstDigest != claimedDigest || stored[1].InboxProvenance != nil {
		t.Fatal("projection metadata entered canonical working-turn replay identity")
	}
}
