package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A reroute written before a crash survives the restart: the old row is
// rerouted, not held for a re-send to the old destination, and the new row is
// held pending to the new destination with the nonces its line wrote.
func TestBootRebuildsRerouteToNewDestination(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	transcriptFileRegistry.Lock()
	prior := transcriptFileRegistry.last
	transcriptFileRegistry.last = files
	transcriptFileRegistry.Unlock()
	defer func() {
		transcriptFileRegistry.Lock()
		transcriptFileRegistry.last = prior
		transcriptFileRegistry.Unlock()
	}()
	ctx := context.Background()
	const conv, op = "conv-reroute", "op-1"
	reply := strings.Repeat("a", 2500)
	result, _ := json.Marshal(seam.Result{Outcome: seam.OutcomeCompleted, Response: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: reply}}}})
	if _, err = files.AppendResult(ctx, conv, op, 1, result, nil, nil); err != nil {
		t.Fatal(err)
	}
	oldDest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "111", BindingRev: 1, ConfigRev: 1}
	newDest := seam.DiscordDestination{IntegrationID: "i2", BotID: "b2", OperatorID: "op", DMChannelID: "222", BindingRev: 4, ConfigRev: 2}
	old := seam.DiscordDelivery{DeliveryID: "d-old", EndpointID: "e1", AttachmentID: "a1", ConversationID: conv, OperationID: op, Destination: oldDest,
		ThroughSequence: 7, AttemptID: "att-old"}
	old.Chunks = renderDiscordChunks(reply, nil, true, old.DeliveryID)
	if err = appendDiscordSendingLine(old, old.AttemptID, true, 0, true); err != nil {
		t.Fatal(err)
	}
	next := old
	next.DeliveryID, next.Destination, next.AttemptID = "d-new", newDest, ""
	next.Chunks = renderDiscordChunks(reply, nil, true, next.DeliveryID)
	if err = appendDiscordRerouteLine(old.DeliveryID, next, "fixture-reroute-command", 0, true); err != nil {
		t.Fatal(err)
	}
	resetDiscordBooks()
	s := &Store{log: slog.Default(), transcriptFiles: files}
	if err = s.RecoverDiscordDeliveries(ctx, seam.SurfaceEndpoint{EndpointID: "e1"}); err != nil {
		t.Fatal(err)
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	o, n := st.deliveries["d-old"], st.deliveries["d-new"]
	if o == nil || o.delivery.Status != "rerouted" {
		t.Fatalf("old row was not rerouted: %+v", o)
	}
	if n == nil || n.delivery.Status != "pending" || n.delivery.Destination.DMChannelID != "222" || n.delivery.Destination.BindingRev != 4 ||
		n.delivery.ThroughSequence != 7 || len(n.delivery.Chunks) != len(next.Chunks) {
		t.Fatalf("new row was not held for the new destination: %+v", n)
	}
	for i, c := range n.delivery.Chunks {
		if c.Nonce != next.Chunks[i].Nonce {
			t.Fatalf("chunk %d nonce differs from the reroute line", i)
		}
	}
}
