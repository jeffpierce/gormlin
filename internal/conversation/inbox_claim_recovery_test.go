package conversation

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
