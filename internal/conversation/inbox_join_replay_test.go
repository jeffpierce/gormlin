package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOperatorInboxRestartAfterClaim(t *testing.T) {
	for _, phase := range []string{"aborted_before_admission", "admission_written"} {
		t.Run(phase, func(t *testing.T) {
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

			beforeAdmission := errors.New("synthetic config failure before admission")
			aborted := phase == "aborted_before_admission"
			if aborted {
				s.configRevisionCheck = func(context.Context, uint64) error { return beforeAdmission }
			}
			err = s.BeginDispatch(ctx, cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
			if aborted {
				if !errors.Is(err, beforeAdmission) {
					t.Fatalf("expected pre-admission config failure, got %v", err)
				}
				claimSettleWG.Wait()
			} else if err != nil {
				t.Fatalf("write admission: %v", err)
			}

			restartInboxForReplayTest(t, s)
			requireReplayClaim(t, s, item, op, aborted)
			if aborted {
				got := requireSingleReplayItem(t, s, target.ConversationID, item.ItemID)
				if got.OperationID != "" {
					t.Fatalf("pending item kept the aborted operation: %+v", got)
				}
			} else {
				requireReplayReview(t, s, item, op)
			}
		})
	}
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
	restartInboxForReplayTest(t, s)
	requireReplayClaim(t, s, sent, op, false)
	requireReplayReview(t, s, sent, op)

	// The scanner can coalesce repeated queue facts for an ID in one transcript.
	// Count the persisted placements as well as checking the runnable batch.
	ids, err := s.transcriptFiles.ConversationIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	placements := 0
	for _, id := range ids {
		rows, err := s.transcriptFiles.FactHistory(ctx, id, factInboxQueue)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range rows {
			var row inboxQueueLine
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			if row.Op == inboxLineQueue && row.ItemID == sent.ItemID {
				placements++
				if id != string(main.ConversationID) || row.Replay == nil || row.Replay.Kind != agentMainMessageProducer || row.Replay.SourceOwned {
					t.Fatalf("unexpected queue placement in %s: %s", id, raw)
				}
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

func requireReplayReview(t *testing.T, s *Store, item seam.InboxItem, operation seam.OpaqueID) {
	t.Helper()
	got, found := s.ReadInboxItem(item.ItemID)
	if !found || got.State != seam.InboxStateFailed || got.Cause != "host_interrupted_delivery_unknown" || got.OperationID != operation {
		t.Fatalf("want review-only item %s for operation %s, got %+v (found=%t)", item.ItemID, operation, got, found)
	}
	if batch, err := s.PrepareInboxStart(context.Background(), item.ConversationID); err != nil || len(batch) != 0 {
		t.Fatalf("review-only item yielded a runnable batch: %+v, error %v", batch, err)
	}
}

func requireReplayClaim(t *testing.T, s *Store, item seam.InboxItem, operation seam.OpaqueID, aborted bool) {
	t.Helper()
	rows, err := s.transcriptFiles.FactHistory(context.Background(), string(item.ConversationID), factInboxClaim)
	if err != nil {
		t.Fatal(err)
	}
	wantPhases := []string{""}
	if aborted {
		wantPhases = append(wantPhases, "claim_aborted")
	}
	if len(rows) != len(wantPhases) {
		t.Fatalf("want %d claim facts for item %s, got %s", len(wantPhases), item.ItemID, rows)
	}
	var claimID seam.OpaqueID
	for i, raw := range rows {
		var fact inboxClaimFact
		if err := json.Unmarshal(raw, &fact); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			claimID = fact.ClaimID
		}
		if claimID == "" || fact.ClaimID != claimID || fact.Operation != operation || fact.Phase != wantPhases[i] ||
			len(fact.Items) != 1 || fact.Items[0] != item.ItemID {
			t.Fatalf("unexpected claim fact: %s", raw)
		}
	}
}
