package heartbeat

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestScheduleCanFollowConversationChoiceAtDispatch(t *testing.T) {
	agent := seam.OpaqueID("agent")
	destination := seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: agent, HeadID: "head"}
	if err := validateScheduleInput(agent, destination, seam.WorkBindingIntent{}, nil, 1, mustTiming(t, 60, ""),
		seam.TextContent("run this later"), time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatalf("route-free schedule should defer provider selection to the inbox turn: %v", err)
	}
	if validSelection(seam.WorkBindingIntent{ModelBindingID: "stale-binding"}, nil) {
		t.Fatal("partial historical route data was treated as a complete selection")
	}
}
