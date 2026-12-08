package goals

import (
	"context"
	"testing"
)

func TestChildConversationBackfillErrorDoesNotHoldSiblingOrigin(t *testing.T) {
	s, _, goalID, _ := backfillScopeFixture(t)

	_, _, held, err := s.HoldGoalChildConversation(context.Background(), "child-chat")
	if err != nil || held {
		t.Fatalf("sibling origin was held by another child's backfill failure: held=%v err=%v", held, err)
	}
	s.childHolds.mu.Lock()
	count := len(s.childHolds.held[goalID])
	s.childHolds.mu.Unlock()
	if count != 0 {
		t.Fatalf("failed sibling registered %d held conversations", count)
	}
}
