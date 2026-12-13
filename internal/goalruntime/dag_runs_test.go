package goalruntime

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalTargetConversationLineageAllowsLatestCoordinates(t *testing.T) {
	original := seam.ConversationCoordinate{ConversationID: "primary", StandingAgentID: "owner", HeadID: "old-head", Generation: 2}
	advanced := seam.ConversationCoordinate{ConversationID: "primary", StandingAgentID: "owner", HeadID: "new-head", Generation: 9}
	got := goalTargetConversationIDs(seam.GoalTarget{StandingAgentID: "owner", Original: original, Current: advanced, ChainState: "current"})
	if len(got) != 1 || got[0] != "primary" {
		t.Fatalf("advanced latest coordinate on original conversation = %v", got)
	}
	successor := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: "owner", HeadID: "rollover-head", Generation: 1}
	latestSuccessor := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: "owner", HeadID: "latest-head", Generation: 5}
	got = goalTargetConversationIDs(seam.GoalTarget{StandingAgentID: "owner", Original: original, Current: latestSuccessor,
		SuccessorLinks: []seam.GoalTargetSuccessor{{Predecessor: advanced, Successor: successor}}, ChainState: "committed_successors"})
	if len(got) != 2 || got[0] != "primary" || got[1] != "successor" {
		t.Fatalf("advanced predecessor and latest successor coordinates = %v", got)
	}
}
