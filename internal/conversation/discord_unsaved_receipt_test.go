package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func withTranscriptRegistry(t *testing.T, files *TranscriptFiles) (restore func()) {
	t.Helper()
	transcriptFileRegistry.Lock()
	prior := transcriptFileRegistry.last
	transcriptFileRegistry.last = files
	transcriptFileRegistry.Unlock()
	return func() {
		transcriptFileRegistry.Lock()
		transcriptFileRegistry.last = prior
		transcriptFileRegistry.Unlock()
	}
}

func discordTestDelivery(conv seam.OpaqueID, id seam.OpaqueID, status string) seam.DiscordDelivery {
	dest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "111", BindingRev: 1, ConfigRev: 1}
	d := seam.DiscordDelivery{DeliveryID: id, EndpointID: "e1", AttachmentID: "a1", ConversationID: conv, OperationID: "op-1", Destination: dest,
		Status: status, ThroughSequence: 7, RemoteMessageIDs: []string{}}
	d.Chunks = renderDiscordChunks("hello", nil, true, id)
	return d
}

// A post that Discord took is recorded as sent from memory even when its
// transcript line cannot be saved. It is never sent again, nothing is held
// behind the unsaved line, and the line is written in the background.
func TestSentDiscordPostIsNotSentAgainWhenItsLineCannotBeSaved(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	ctx := context.Background()
	endpoint := seam.SurfaceEndpoint{EndpointID: "e1"}
	d := discordTestDelivery(from.ConversationID, seam.NewOpaqueID(), "pending")
	discordState.mu.Lock()
	discordState.deliveries[d.DeliveryID] = &discordRecord{delivery: d, final: true}
	discordState.mu.Unlock()
	attempt := d
	attempt.Status, attempt.AttemptID, attempt.AttemptedAt = "sending", "att-1", time.Now().UTC()
	if err := s.RecordDiscordDelivery(ctx, endpoint, attempt); err != nil {
		t.Fatal(err)
	}
	delivered := attempt
	delivered.Status, delivered.RemoteMessageIDs = "delivered", []string{"remote-1"}
	restore := withTranscriptRegistry(t, brokenTranscriptFiles(t))
	err := s.RecordDiscordDelivery(ctx, endpoint, delivered)
	restore()
	if err != nil {
		t.Fatalf("a sent post was reported as failed because its line was not saved: %v", err)
	}
	discordSettleWG.Wait()
	got, err := discordDeliveryByID(d.DeliveryID)
	if err != nil || got.Status != "delivered" || len(got.RemoteMessageIDs) != 1 {
		t.Fatalf("sent post: %+v %v", got, err)
	}
	if pending, _ := readDiscordUnresolved(endpoint, d.Destination); pending != nil {
		t.Fatalf("a sent post is queued to go again: %+v", pending)
	}
	if _, err = s.RerouteDiscordDelivery(ctx, endpoint, d.DeliveryID, seam.DiscordDestination{IntegrationID: "i2", BotID: "b2", OperatorID: "op", DMChannelID: "222", BindingRev: 2, ConfigRev: 1}, seam.NewOpaqueID()); err == nil {
		t.Fatal("a sent post was rerouted")
	}
	// The same result reported again is not an error and not a second send.
	if err = s.RecordDiscordDelivery(ctx, endpoint, delivered); err != nil {
		t.Fatalf("the same result again: %v", err)
	}
}

// A reroute is not held behind an earlier outcome whose line is unsaved, and
// its own line failing does not stop it: both are decided in memory.
func TestDiscordRerouteNotHeldBehindUnsavedOutcome(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	ctx := context.Background()
	endpoint := seam.SurfaceEndpoint{EndpointID: "e1"}
	sent := discordTestDelivery(from.ConversationID, seam.NewOpaqueID(), "delivered")
	waiting := discordTestDelivery(from.ConversationID, seam.NewOpaqueID(), "failed")
	discordState.mu.Lock()
	discordState.deliveries[sent.DeliveryID] = &discordRecord{delivery: sent, final: true}
	discordState.deliveries[waiting.DeliveryID] = &discordRecord{delivery: waiting, final: true}
	// The reply is already rendered, so the reroute does not rebuild it from the transcript.
	discordState.projections[discordProjectionKey{waiting.EndpointID, waiting.Destination.IntegrationID, waiting.ConversationID, waiting.OperationID, waiting.Destination.BindingRev}] = &discordProjection{Content: "hello", RemoteIDs: []string{}, Revision: 1}
	discordState.mu.Unlock()
	discordRerouteBook.mu.Lock()
	discordRerouteBook.starts[waiting.DeliveryID] = 0
	discordRerouteBook.outcomes[sent.DeliveryID] = &discordOutcomeReservation{observed: sent,
		err: &TranscriptAppendError{ConversationID: string(from.ConversationID), EntryID: "entry", MayHaveWritten: false, Err: context.DeadlineExceeded}}
	discordRerouteBook.mu.Unlock()
	t.Cleanup(func() {
		discordRerouteBook.mu.Lock()
		delete(discordRerouteBook.outcomes, sent.DeliveryID)
		delete(discordRerouteBook.starts, waiting.DeliveryID)
		discordRerouteBook.mu.Unlock()
	})
	restore := withTranscriptRegistry(t, brokenTranscriptFiles(t))
	next, err := s.RerouteDiscordDelivery(ctx, endpoint, waiting.DeliveryID,
		seam.DiscordDestination{IntegrationID: "i2", BotID: "b2", OperatorID: "op", DMChannelID: "222", BindingRev: 2, ConfigRev: 1}, seam.NewOpaqueID())
	restore()
	if err != nil {
		t.Fatalf("reroute refused: %v", err)
	}
	discordSettleWG.Wait()
	old, _ := discordDeliveryByID(waiting.DeliveryID)
	if old.Status != "rerouted" || next.Status != "pending" || next.Destination.DMChannelID != "222" {
		t.Fatalf("reroute not applied: old=%+v next=%+v", old, next)
	}
}
