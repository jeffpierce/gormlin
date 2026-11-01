package codex

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRelatedGoalReferenceSurvivesNativeColdResumeDeveloperProjection(t *testing.T) {
	req := seam.DispatchRequest{PermissionTier: testFullTier, Continuation: &seam.ContinuationControl{},
		RelatedGoalContext: []seam.GoalReferenceContext{{GoalID: "paused", Revision: 3, State: seam.GoalPaused,
			Spec: seam.GoalSpec{Objective: "saved goal context"}}}}
	params, instructions, _, err := compactionResumeParams(req, seam.ContinuationDecision{Mode: seam.ContinuationResume})
	section := provider.RelatedGoalContextInstructions(req.RelatedGoalContext)
	if err != nil || section == "" || !strings.Contains(instructions, section) || params["developerInstructions"] != instructions {
		t.Fatal("native cold-resume instructions lost the common informational goal section")
	}
	if req.GoalInstructions != "" || len(req.HostGoalControlEvents) != 0 {
		t.Fatal("reference projection created active goal authority")
	}
}
