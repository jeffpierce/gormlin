package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A claimed message the provider never took has no settle line: a restart
// offers it again (a possible double delivery, by design).
func TestOperatorInboxRestartAfterClaim(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	item, err := s.SubmitInbox(ctx, localGateCommand(target.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	batch := requireSingleReplayItem(t, s, target.ConversationID, item.ItemID)
	cmd, op := claimCommand(target, []seam.InboxItem{batch}), seam.NewOpaqueID()
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, string(op))
		journal.mu.Unlock()
	})
	if err = s.BeginDispatch(ctx, cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}}); err != nil {
		t.Fatalf("write admission: %v", err)
	}
	restartInboxForReplayTest(t, s)
	requireSingleReplayItem(t, s, target.ConversationID, item.ItemID)
}

func TestAgentMainMessageRestartBeforeAndAfterClaim(t *testing.T) {
	ctx := context.Background()
	s, main, _ := rehomeFixture(t)
	authority := config.NewAuthority(config.Defaults(), nil)
	authority.SetStandingAgentEntries(mainMessageAgents{
		main.StandingAgentID: {StandingAgentID: main.StandingAgentID, DisplayName: "Target", Enabled: true, Standing: true},
	})
	oldAuthority := hub.standingAuthority()
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetStandingAgentAuthority(authority)
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
		t.Fatal(err)
	}
	sent, err := s.SendMainMessage(ctx, ctx, "test", seam.StandingAgentID, main.StandingAgentID, "handoff", "urgent")
	if err != nil {
		t.Fatal(err)
	}

	restartInboxForReplayTest(t, s)
	got := requireSingleReplayItem(t, s, main.ConversationID, sent.ItemID)
	want := seam.InboxAgentMessage{SenderID: seam.StandingAgentID, SenderName: "Prime", TargetID: main.StandingAgentID, Urgency: "urgent"}
	// The inbox uses CreatedAt as the message's sent time.
	if got.AgentMessage == nil || *got.AgentMessage != want || sent.CreatedAt.IsZero() || !got.CreatedAt.Equal(sent.CreatedAt) {
		t.Fatalf("restored message metadata = %+v, sent at %v; want %+v, sent at %v", got.AgentMessage, got.CreatedAt, want, sent.CreatedAt)
	}

	op := seam.NewOpaqueID()
	if err := s.claimInboxStart(ctx, claimCommand(main, []seam.InboxItem{got}), op); err != nil {
		t.Fatal(err)
	}
	// Claimed, never delivered: no settle line, so the restart offers it again.
	restartInboxForReplayTest(t, s)
	requireSingleReplayItem(t, s, main.ConversationID, sent.ItemID)

	placements := 0
	for _, row := range queueLogLines(t, s) {
		if row.Op == inboxLineQueue && row.ItemID == sent.ItemID {
			placements++
			if row.Item.ConversationID != main.ConversationID || row.Replay == nil || row.Replay.Kind != agentMainMessageProducer || row.Replay.SourceOwned {
				t.Fatalf("unexpected queue placement: %+v", row)
			}
		}
	}
	if placements != 1 {
		t.Fatalf("agent message queue placements = %d, want 1", placements)
	}
}

func restartInboxForReplayTest(t *testing.T, s *Store) {
	t.Helper()
	files, err := NewTranscriptFiles(s.transcriptFiles.root)
	if err != nil {
		t.Fatal(err)
	}
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	s.transcriptFiles = files
	for range 2 {
		if err := s.RestoreDurableInbox(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func requireSingleReplayItem(t *testing.T, s *Store, conversation, item seam.OpaqueID) seam.InboxItem {
	t.Helper()
	batch, err := s.PrepareInboxStart(context.Background(), conversation)
	if err != nil || len(batch) != 1 || batch[0].ItemID != item || batch[0].State != seam.InboxStatePending || batch[0].Cause != "" {
		current, _ := s.ReadInboxItem(item)
		t.Fatalf("want one pending item %s, got batch %+v, item %+v, error %v", item, batch, current, err)
	}
	return batch[0]
}
