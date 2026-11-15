package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A withdrawal and a claim compete at the inbox owner. Exactly one wins;
// after reopening, neither the claimed nor withdrawn wake can be replayed.
func TestGoalWakeClaimVersusWithdrawal(t *testing.T) {
	for _, boundary := range []string{"next_turn", "tool_round"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := context.Background()
			s, target, _ := rehomeFixture(t)
			wake := rehomeWake(t, s, target)
			items, err := s.PrepareInboxStart(ctx, target.ConversationID)
			if err != nil || len(items) != 1 {
				t.Fatalf("pending: %+v %v", items, err)
			}
			start := make(chan struct{})
			claimDone, removeDone := make(chan error, 1), make(chan error, 1)
			operation := seam.NewOpaqueID()
			go func() {
				<-start
				if boundary == "next_turn" {
					claimDone <- s.claimInboxStart(ctx, seam.SendCommand{ConversationID: target.ConversationID,
						InboxItems: []seam.OpaqueID{wake.WorkOriginID}, InboxBatch: items, Input: seam.InboxContent(items)}, operation)
				} else {
					_, claimErr := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: operation, Conversation: target}, 0)
					claimDone <- claimErr
				}
			}()
			go func() {
				<-start
				_, removeErr := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: target.ConversationID},
					ItemID: wake.WorkOriginID, ExpectedRevision: 1}, true)
				removeDone <- removeErr
			}()
			close(start)
			claimErr, removeErr := <-claimDone, <-removeDone
			item, found := s.ReadInboxItem(wake.WorkOriginID)
			if !found || (item.State != seam.InboxStatePreparing && item.State != seam.InboxStateRemoved) {
				t.Fatalf("claim=%v remove=%v item=%+v", claimErr, removeErr, item)
			}
			if item.State == seam.InboxStatePreparing && (claimErr != nil || removeErr == nil) {
				t.Fatalf("claim winner: claim=%v remove=%v", claimErr, removeErr)
			}
			if item.State == seam.InboxStateRemoved && removeErr != nil {
				t.Fatalf("withdrawal winner: %v", removeErr)
			}
			processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
			reopened := NewStore(s.homes, nil)
			if err = reopened.EnableTranscriptFiles(filepath.Clean(s.transcriptFiles.root)); err != nil {
				t.Fatal(err)
			}
			goalTarget := seam.GoalTarget{StandingAgentID: target.StandingAgentID, Original: target, Current: target, ChainState: "current"}
			observation, err := reopened.InspectGoalWakeRecovery(ctx, goalTarget, "goal", wake.CommandID, wake.WorkOriginID)
			want := "settled"
			if item.State == seam.InboxStatePreparing {
				want = "claimed"
			}
			if err != nil || observation.State != want {
				t.Fatalf("reopened %s: %+v %v", want, observation, err)
			}
			if _, err = reopened.RestoreGoalWake(ctx, goalTarget, "goal", wake.CommandID, wake.WorkOriginID,
				func(context.Context, seam.WakeAdmission) error { t.Fatal("terminal wake rebound"); return nil }); err == nil {
				t.Fatal("terminal wake restored")
			}
		})
	}
}
