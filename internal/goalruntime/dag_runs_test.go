package goalruntime

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalTargetConversationLineageAllowsLatestCoordinates(t *testing.T) {
	original := seam.ConversationCoordinate{ConversationID: "primary", StandingAgentID: "owner", HeadID: "old-head", Generation: 2}
	advanced := seam.ConversationCoordinate{ConversationID: "primary", StandingAgentID: "owner", HeadID: "new-head", Generation: 9}
	got, err := goalTargetConversationIDs(seam.GoalTarget{StandingAgentID: "owner", Original: original, Current: advanced, ChainState: "current"})
	if err != nil || len(got) != 1 || got[0] != "primary" {
		t.Fatalf("advanced latest coordinate on original conversation = %v, err=%v", got, err)
	}
	successor := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: "owner", HeadID: "rollover-head", Generation: 1}
	latestSuccessor := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: "owner", HeadID: "latest-head", Generation: 5}
	got, err = goalTargetConversationIDs(seam.GoalTarget{StandingAgentID: "owner", Original: original, Current: latestSuccessor,
		SuccessorLinks: []seam.GoalTargetSuccessor{{Predecessor: advanced, Successor: successor}}, ChainState: "committed_successors"})
	if err != nil || len(got) != 2 || got[0] != "primary" || got[1] != "successor" {
		t.Fatalf("advanced predecessor and latest successor coordinates = %v, err=%v", got, err)
	}
}
