package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An event (its line has no saved item) that is readmitted under a new item
// has two event lines in its Discord fact file. After a restart the later line
// wins, so a redelivery is answered with the replacement and queues nothing.
func TestDiscordReadmittedEventSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	if err := RegisterDiscordRoute("integration", "bot", "channel", "prior", target.ConversationID, "attachment"); err != nil {
		t.Fatal(err)
	}
	a := seam.DiscordInboxAdmission{Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"},
		Source: seam.DiscordSourceEvent{IntegrationID: "integration", EventID: "legacy-restart", BotID: "bot", OperatorID: "operator", DMChannelID: "channel",
			BindingRev: 1, ConfigRev: 1, RouteIntent: &seam.DiscordRouteIntent{RemoteMessageID: "prior"}}, Content: seam.TextContent("hello")}
	dest := seam.DiscordDestination{IntegrationID: "integration", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", BindingRev: 1, ConfigRev: 1}
	legacy := discordEventLine{IntegrationID: "integration", EventID: "legacy-restart", BotID: "bot", OperatorID: "operator", DMChannelID: "channel",
		ItemID: seam.NewOpaqueID(), Destination: &dest}
	if err := s.transcriptFiles.AppendFact(ctx, string(target.ConversationID), factDiscordEventAdmitted, legacy); err != nil {
		t.Fatal(err)
	}
	// restart rebuilds the Discord books from its own fact file on disk, as
	// boot does; the inbox stays as its queue log would put it back.
	restart := func() {
		t.Helper()
		resetDiscordBooks()
		if err := RegisterDiscordRoute("integration", "bot", "channel", "prior", target.ConversationID, "attachment"); err != nil {
			t.Fatal(err)
		}
		fresh, err := NewTranscriptFiles(s.transcriptFiles.root)
		if err != nil {
			t.Fatal(err)
		}
		if lines, _, err := fresh.scanDiscordFacts(target.ConversationID); err != nil || lines == 0 {
			t.Fatalf("rebuild: lines=%d err=%v", lines, err)
		}
	}
	restart()
	readmitted, err := s.SubmitDiscordInbox(ctx, a)
	if err != nil || readmitted.Duplicate || readmitted.Item.ItemID == legacy.ItemID {
		t.Fatalf("legacy readmission: %+v %v", readmitted, err)
	}
	restart()
	// The loaded transcript's lines are applied again later; the older line
	// must not take the event back.
	if err := registerLoadedDiscordRoutes(); err != nil {
		t.Fatal(err)
	}
	queued := discordItemCount(s, target.ConversationID)
	redelivered, err := s.SubmitDiscordInbox(ctx, a)
	if err != nil || !redelivered.Duplicate || redelivered.Item.ItemID != readmitted.Item.ItemID {
		t.Fatalf("redelivery after restart: got item %s duplicate=%v err=%v; want the readmitted item %s",
			redelivered.Item.ItemID, redelivered.Duplicate, err, readmitted.Item.ItemID)
	}
	if n := discordItemCount(s, target.ConversationID); n != queued {
		t.Fatalf("redelivery after restart queued %d Discord items; want %d", n, queued)
	}
}

func discordItemCount(s *Store, conversation seam.OpaqueID) int {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.inbox {
		if r.item.ConversationID == conversation && r.item.Transport == "discord" {
			n++
		}
	}
	return n
}
