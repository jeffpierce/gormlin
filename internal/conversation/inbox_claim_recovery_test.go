package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A claim attempt that failed with its record half written is released in memory
// by whoever meets it next; the transcript record is completed in the background.
func TestClaimRecoveryExactPartialFacts(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(map[bool]string{false: "same", true: "mismatched_abort"}[mismatch], func(t *testing.T) {
			ctx := context.Background()
			s, target, items := claimFixture(t)
			op := seam.NewOpaqueID()
			f := s.flight()
			scope, flush := stateNotificationScope(ctx)
			f.mu.Lock()
			attempt, err := s.beginInboxClaimLocked(scope, f, items, op, "next_turn", 0)
			f.mu.Unlock()
			flush()
			if err != nil || len(attempt.steps) != 2 {
				t.Fatalf("claim attempt: %+v %v", attempt, err)
			}
			files := s.transcriptFiles
			unlockConv1 := files.lockConv(string(target.ConversationID), "test")
			state, _, _, err := files.state(string(target.ConversationID))
			if err != nil {
				unlockConv1()
				t.Fatal(err)
			}
			jobEntry := state.ordered[len(state.ordered)-1].EntryID
			unlockConv1()
			if err := files.AppendFact(ctx, string(target.ConversationID), attempt.steps[0].name, attempt.steps[0].abort); err != nil {
				t.Fatal(err)
			}
			unlockConv2 := files.lockConv(string(target.ConversationID), "test")
			state, _, _, err = files.state(string(target.ConversationID))
			if err != nil {
				unlockConv2()
				t.Fatal(err)
			}
			abortEntry := state.ordered[len(state.ordered)-1].EntryID
			unlockConv2()
			f.mu.Lock()
			attempt.aborting = true
			attempt.steps[0].abortErr = &TranscriptAppendError{ConversationID: string(target.ConversationID), EntryID: abortEntry, MayHaveWritten: true, Err: errors.New("synthetic uncertain abort")}
			attempt.steps[1].claimed = false
			attempt.steps[1].claimErr = &TranscriptAppendError{ConversationID: string(target.ConversationID), EntryID: jobEntry, MayHaveWritten: true, Err: errors.New("synthetic uncertain claim")}
			if mismatch {
				wrong := attempt.steps[0].abort.(goalWakeFact)
				wrong.Operation = seam.NewOpaqueID()
				attempt.steps[0].abort = wrong
			}
			f.mu.Unlock()
			err = s.RecoverInbox(ctx, target.ConversationID, nil)
			if err != nil {
				t.Fatal(err)
			}
			if mismatch {
				// The record cannot be completed (the abort line does not match), but
				// nothing refuses: the claim is undone and the items are pending again.
				claimSettleWG.Wait()
				pending, err := s.ListPendingInboxForConversation(ctx, target.ConversationID, "")
				if err != nil || len(pending) != len(items) {
					t.Fatalf("released claim did not return its items: %d %v", len(pending), err)
				}
				return
			}
			assertClaimsAborted(t, s, target, op, items)
			if _, ok := dispatchIntentFor(string(op)); ok {
				t.Fatal("recovery installed a dispatch")
			}
			for _, item := range items {
				if item.Origin == "goal" {
					goal := seam.GoalTarget{StandingAgentID: target.StandingAgentID, Original: target, Current: target, ChainState: "current"}
					observed, err := s.InspectGoalWakeRecovery(ctx, goal, "goal", item.Send.CommandID, item.ItemID)
					if err != nil || observed.State != "live" {
						t.Fatalf("goal recovery: %+v %v", observed, err)
					}
				} else if item.Origin == "job" {
					_, _, claimed, _, err := s.jobWakeHistory(ctx, []seam.OpaqueID{target.ConversationID}, item.Send.CommandID)
					if err != nil || claimed {
						t.Fatalf("job recovery claimed=%v err=%v", claimed, err)
					}
				}
			}
		})
	}
}

func TestClaimAbortHistoryRequiresExactAttemptAndOrder(t *testing.T) {
	var h inboxClaimHistory
	item, op, claim := seam.OpaqueID("item"), seam.OpaqueID("operation"), seam.OpaqueID("attempt")
	h.observe("conversation", item, op, claim, "tool_round", 3, true)
	h.observe("conversation", item, op, claim, "tool_round", 3, false)
	h.observe("conversation", item, op, claim, "tool_round", 4, true)
	h.observe("another", item, op, claim, "tool_round", 3, true)
	h.observe("conversation", item, "other-operation", claim, "tool_round", 3, true)
	if !h.claimed(item) {
		t.Fatal("unpaired or mismatched abort cleared the claim")
	}
	h.observe("conversation", item, op, claim, "tool_round", 3, true)
	if h.claimed(item) {
		t.Fatal("exact later abort did not release its claim")
	}
	h.observe("conversation", item, op, "", "tool_round", 0, false)
	h.observe("conversation", item, op, "", "tool_round", 0, true)
	if !h.claimed(item) {
		t.Fatal("legacy claim was cleared without an exact attempt")
	}
}

// A claim whose dispatch or working-turn link already exists is only detached:
// its claim facts stay, no abort is written, and nothing refuses.
func TestClaimReleaseKeepsExistingExposure(t *testing.T) {
	for _, boundary := range []seam.InboxBoundary{"next_turn", "tool_round"} {
		t.Run(string(boundary), func(t *testing.T) {
			ctx := context.Background()
			s, target, items := claimFixture(t)
			op := seam.NewOpaqueID()
			sequence := uint64(0)
			if boundary == "tool_round" {
				sequence = 1
			}
			f := s.flight()
			scope, flush := stateNotificationScope(ctx)
			f.mu.Lock()
			attempt, err := s.beginInboxClaimLocked(scope, f, items, op, boundary, sequence)
			if err == nil {
				attempt.aborting = true
				if boundary == "next_turn" {
					f.inbox[items[0].ItemID].attempt = "bound-attempt"
				}
			}
			f.mu.Unlock()
			flush()
			if err != nil {
				t.Fatal(err)
			}
			if boundary == "tool_round" {
				turn := seam.WorkingTurn{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("already inserted"), ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: items[0].ItemID}}}
				if err := insertWorkingTurn(ctx, op, turn); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RecoverInbox(ctx, target.ConversationID, nil); err != nil {
				t.Fatalf("release refused: %v", err)
			}
			claimSettleWG.Wait()
			f.mu.Lock()
			held := f.inbox[items[0].ItemID].claim
			f.mu.Unlock()
			if held != nil {
				t.Fatal("exposed claim still holds its item")
			}
			for _, name := range []string{goalWakeFactName, jobResultWakeFact} {
				rows, err := s.strictInboxClaimHistory(ctx, target.ConversationID, name)
				if err != nil {
					t.Fatal(err)
				}
				for _, raw := range rows {
					if strings.Contains(string(raw), "claim_aborted") {
						t.Fatalf("exposed claim was aborted: %s", raw)
					}
				}
			}
		})
	}
}
