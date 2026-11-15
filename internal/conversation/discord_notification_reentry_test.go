package conversation

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type localDiscordReentrySink struct {
	mu    sync.Mutex
	count int
}

func (s *localDiscordReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	_, _ = discordDeliveryByID("reentry-probe")
	s.mu.Lock()
	s.count++
	s.mu.Unlock()
}
func TestLocalDiscordBindAndDeliveryReentry(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	sink := &localDiscordReentrySink{}
	s.SetStateChangeSink(sink)
	ctx := context.Background()
	source := seam.DiscordSourceEvent{IntegrationID: "integration", BotID: "bot", DMChannelID: "channel", RouteIntent: &seam.DiscordRouteIntent{RemoteThreadID: "thread"}}
	localFinish(t, func() error {
		return bindDiscordThreadContext(ctx, source, from, seam.ConversationAttachment{AttachmentID: "attachment"})
	})
	dest := seam.DiscordDestination{IntegrationID: "integration", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", BindingRev: 1, ConfigRev: 1}
	original := seam.DiscordDelivery{DeliveryID: seam.NewOpaqueID(), EndpointID: "endpoint", AttachmentID: "attachment", ConversationID: from.ConversationID, OperationID: "operation", Destination: dest, Status: "pending"}
	discordState.mu.Lock()
	discordState.deliveries[original.DeliveryID] = &discordRecord{delivery: original}
	discordState.mu.Unlock()
	observed := original
	observed.Status = "sending"
	observed.AttemptID = seam.NewOpaqueID()
	observed.AttemptedAt = time.Now().UTC()
	localFinish(t, func() error {
		return s.RecordDiscordDelivery(ctx, seam.SurfaceEndpoint{EndpointID: "endpoint"}, observed)
	})
	got, err := discordDeliveryByID(original.DeliveryID)
	if err != nil || got.Status != "sending" || got.AttemptID != observed.AttemptID {
		t.Fatalf("delivery=%+v err=%v", got, err)
	}
	sink.mu.Lock()
	count := sink.count
	sink.mu.Unlock()
	if count < 6 {
		t.Fatalf("missing bound/delivery activity events: %d", count)
	}
}
func TestLocalDiscordPartialWriteStillNotifies(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	sink := &localDiscordReentrySink{}
	s.SetStateChangeSink(sink)
	ctx, finish := stateNotificationScope(context.Background())
	source := seam.DiscordSourceEvent{IntegrationID: "integration", BotID: "bot", DMChannelID: "channel", EventID: "event", RouteIntent: &seam.DiscordRouteIntent{RemoteThreadID: "partial-thread"}}
	if err := bindDiscordThreadContext(ctx, source, from, seam.ConversationAttachment{AttachmentID: "attachment"}); err != nil {
		finish()
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		finish()
		t.Fatal(err)
	}
	transcriptFileRegistry.Lock()
	prior := transcriptFileRegistry.last
	transcriptFileRegistry.last = &TranscriptFiles{root: blocked, open: map[string]*transcriptFileState{}}
	transcriptFileRegistry.Unlock()
	err := appendDiscordEventAdmittedContext(ctx, from.ConversationID, source, seam.NewOpaqueID())
	transcriptFileRegistry.Lock()
	transcriptFileRegistry.last = prior
	transcriptFileRegistry.Unlock()
	if err == nil {
		finish()
		t.Fatal("expected local event write failure")
	}
	localFinish(t, func() error { finish(); return nil })
	sink.mu.Lock()
	count := sink.count
	sink.mu.Unlock()
	if count < 3 {
		t.Fatalf("earlier durable binding was not signaled: %d", count)
	}
}
