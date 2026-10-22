package contextplan

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRelatedGoalContextEstimateIncludesExactCommonHostBytes(t *testing.T) {
	base := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("What is this stopped goal?")}}
	req := base
	req.RelatedGoalContext = []seam.GoalReferenceContext{{GoalID: "g", Revision: 9, State: seam.GoalStopped,
		Spec: seam.GoalSpec{Objective: "retained saved specification"}}}
	projected, err := Project(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(base.Command.Input)
	settings, _ := json.Marshal(base.RequestSettings)
	bytes := len(input) + len(settings) + len(provider.RelatedGoalContextInstructions(req.RelatedGoalContext))
	want := int64((bytes+2)/3 + 24)
	if got := Estimate(projected); got != want || got <= Estimate(base) {
		t.Fatalf("reference estimate=%d, want exact framing estimate %d", got, want)
	}
	if len(projected.HostGoalControlEvents) != 0 || projected.GoalInstructions != "" || len(projected.CurrentPromptInput().Blocks) != 1 {
		t.Fatal("informational context became a user lifecycle command or active goal instructions")
	}
}
