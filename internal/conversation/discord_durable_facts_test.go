package conversation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// With the Discord books empty, the three Discord fact lines of a transcript
// restore the delivery history, the bound thread and the admitted event.
func TestApplyDiscordFactsRestoreBooks(t *testing.T) {
	st := discordState
	st.mu.Lock()
	st.deliveries, st.threads, st.messages, st.sources = map[seam.OpaqueID]*discordRecord{}, map[discordRouteKey]discordRoute{}, map[discordRouteKey]discordRoute{}, map[[2]string]discordSource{}
	st.mu.Unlock()
	at := time.Date(2026, 11, 1, 1, 2, 3, 0, time.UTC)
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	delivered := discordDeliveredLine{DeliveryID: "d1", AttachmentID: "a1", IntegrationID: "i1", BotID: "b1", DMChannelID: "c1", RemoteMessageIDs: []string{"m1"}}
	got, err := applyDiscordFact("conv1", factDiscordDelivered, at, raw(delivered))
	if err != nil || got.routes != 1 || got.history != 1 {
		t.Fatalf("delivered fact: %+v err=%v", got, err)
	}
	if got, _ = applyDiscordFact("conv1", factDiscordThreadBound, at, raw(discordThreadLine{IntegrationID: "i1", BotID: "b1", DMChannelID: "c1", ThreadID: "t1", AttachmentID: "a1"})); got.threads != 1 {
		t.Fatalf("thread fact: %+v", got)
	}
	if got, _ = applyDiscordFact("conv1", factDiscordEventAdmitted, at, raw(discordEventLine{IntegrationID: "i1", EventID: "e1", BotID: "b1", OperatorID: "op", DMChannelID: "c1", ItemID: "item1"})); got.events != 1 {
		t.Fatalf("event fact: %+v", got)
	}
	if rec := st.deliveries["d1"]; rec == nil || rec.delivery.Status != "delivered" || rec.delivery.ConversationID != "conv1" || !rec.created.Equal(at) {
		t.Fatalf("history row: %+v", rec)
	}
	if r := st.threads[discordRouteKey{"i1", "b1", "c1", "t1"}]; r.conversation != "conv1" {
		t.Fatalf("thread route: %+v", r)
	}
	if src := st.sources[[2]string{"i1", "e1"}]; src.item != "item1" || !src.rebuilt {
		t.Fatalf("event source: %+v", src)
	}
}
