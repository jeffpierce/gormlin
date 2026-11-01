package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func resetDiscordBooks() {
	st := discordState
	st.mu.Lock()
	st.deliveries, st.threads, st.messages, st.sources = map[seam.OpaqueID]*discordRecord{}, map[discordRouteKey]discordRoute{}, map[discordRouteKey]discordRoute{}, map[[2]string]discordSource{}
	st.mu.Unlock()
}

// A delivery whose last transcript line is sending (the process died with its
// create in flight) is held for a re-send of the committed reply with the
// nonces the sending line wrote; a partial one is interrupted, durably, and a
// second boot reads that settled state without acting again.
func TestBootResendsFinishedDeliveryInFlight(t *testing.T) {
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
	const conv, op = "conv-resend", "op-1"
	reply := strings.Repeat("a", 2500)
	result, err := json.Marshal(seam.Result{Response: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: reply}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.AppendResult(ctx, conv, op, 1, "digest", result, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	dest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "123", BindingRev: 1, ConfigRev: 1}
	mk := func(id seam.OpaqueID, final bool) seam.DiscordDelivery {
		d := seam.DiscordDelivery{DeliveryID: id, EndpointID: "e1", AttachmentID: "a1", ConversationID: conv, OperationID: op, Destination: dest}
		d.Chunks = renderDiscordChunks(reply, nil, final, id)
		d.AttemptID = "att-" + id
		if err := appendDiscordSendingLine(d, d.AttemptID, final); err != nil {
			t.Fatal(err)
		}
		return d
	}
	finished := mk("d-final", true)
	mk("d-partial", false)

	boot := func() {
		resetDiscordBooks()
		s := &Store{log: slog.Default(), transcriptFiles: files}
		if err := s.RecoverDiscordDeliveries(ctx, seam.SurfaceEndpoint{EndpointID: "e1"}); err != nil {
			t.Fatal(err)
		}
	}
	boot()
	st := discordState
	st.mu.Lock()
	got, part := st.deliveries["d-final"], st.deliveries["d-partial"]
	if got == nil || got.delivery.Status != "pending" || len(got.delivery.Chunks) != len(finished.Chunks) {
		t.Fatalf("finished delivery was not held for a re-send: %+v", got)
	}
	for i, c := range got.delivery.Chunks {
		if c.Nonce != finished.Chunks[i].Nonce || c.Content != finished.Chunks[i].Content {
			t.Fatalf("chunk %d differs from the interrupted send", i)
		}
	}
	if part == nil || part.delivery.Status != "interrupted" || !strings.Contains(part.delivery.Cause, "partial") {
		t.Fatalf("partial delivery: %+v", part)
	}
	st.mu.Unlock()

	boot() // the partial's interrupted line is durable; the finished one is still sending
	st.mu.Lock()
	defer st.mu.Unlock()
	if r := st.deliveries["d-partial"]; r == nil || r.delivery.Status != "interrupted" {
		t.Fatalf("interrupted state was not durable: %+v", r)
	}
	if r := st.deliveries["d-final"]; r == nil || r.delivery.Status != "pending" {
		t.Fatalf("finished delivery lost its re-send on the second boot: %+v", r)
	}
}
