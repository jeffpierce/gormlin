package goals

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalInboxConversationFollowsRecordedSuccessorChain(t *testing.T) {
	standing := seam.OpaqueID("agent-1")
	original := seam.ConversationCoordinate{ConversationID: "chat-old", StandingAgentID: standing}
	successor := seam.ConversationCoordinate{ConversationID: "chat-new", StandingAgentID: standing}
	target := seam.GoalTarget{Original: original, SuccessorLinks: []seam.GoalTargetSuccessor{{
		Predecessor: original, Successor: successor,
	}}}
	for _, id := range []seam.OpaqueID{original.ConversationID, successor.ConversationID} {
		if !goalInboxConversationOnChain(id, standing, target) {
			t.Fatalf("recorded target conversation %q was rejected", id)
		}
	}
	if goalInboxConversationOnChain("unrelated-chat", standing, target) {
		t.Fatal("unrelated conversation was accepted as a goal target")
	}
	if goalInboxConversationOnChain(successor.ConversationID, "other-agent", target) {
		t.Fatal("successor with a different standing agent was accepted")
	}
}
