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

// An uncertain in-flight request is interrupted on restart, never resent,
// whether its prepared payload was final or partial. The interrupted state is durable.
func TestBootDoesNotResendUncertainDeliveryInFlight(t *testing.T) {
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
	if _, err = files.AppendResult(ctx, conv, op, 1, result, nil, nil); err != nil {
		t.Fatal(err)
	}
	dest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "123", BindingRev: 1, ConfigRev: 1}
	mk := func(id seam.OpaqueID, final bool) seam.DiscordDelivery {
		d := seam.DiscordDelivery{DeliveryID: id, EndpointID: "e1", AttachmentID: "a1", ConversationID: conv, OperationID: op, Destination: dest}
		d.Chunks = renderDiscordChunks(reply, nil, final, id)
		d.AttemptID = "att-" + id
		if err := appendDiscordSendingLine(d, d.AttemptID, final, 0, true); err != nil {
			t.Fatal(err)
		}
		return d
	}
	mk("d-final", true)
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
	if got == nil || got.delivery.Status != "interrupted" || !strings.Contains(got.delivery.Cause, "remote result is unknown") || !strings.Contains(got.delivery.Cause, "not sent again") {
		st.mu.Unlock()
		t.Fatalf("final uncertain delivery was not interrupted: %+v", got)
	}
	if part == nil || part.delivery.Status != "interrupted" || !strings.Contains(part.delivery.Cause, "remote result is unknown") || !strings.Contains(part.delivery.Cause, "not sent again") {
		st.mu.Unlock()
		t.Fatalf("partial uncertain delivery was not interrupted: %+v", part)
	}
	st.mu.Unlock()

	boot() // Both interrupted outcomes remain durable.
	st.mu.Lock()
	final, partial := st.deliveries["d-final"], st.deliveries["d-partial"]
	st.mu.Unlock()
	if final == nil || final.delivery.Status != "interrupted" {
		t.Fatalf("final interrupted state was not durable: %+v", final)
	}
	if partial == nil || partial.delivery.Status != "interrupted" {
		t.Fatalf("partial interrupted state was not durable: %+v", partial)
	}
}
