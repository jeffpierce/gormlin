package bridge

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type goalTagWireAuthority struct {
	seam.GoalAuthority
	got seam.GoalJobTag
}

func (a *goalTagWireAuthority) TagGoalJob(_ context.Context, tag seam.GoalJobTag) (seam.GoalJobTagReceipt, error) {
	a.got = tag
	return seam.GoalJobTagReceipt{}, seam.TypedError{Code: seam.CodeGoalTagUnconfirmed, Message: "The saved goal association could not be confirmed."}
}

type goalTagWireJobs struct{ seam.CommandJobs }

func TestGoalTagUnconfirmedBridgeKeepsTypedStatus(t *testing.T) {
	authority := &goalTagWireAuthority{}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"},
		Lanes: NewLanes(nil), Jobs: goalTagWireJobs{}, GoalAuthority: authority}
	post := sendCommand(t, deps, seam.SchemaJobsGoalTag, map[string]any{"job_id": "run", "goal_id": "goal", "standing_agent_id": "agent"})
	got := refusal(t, post)
	if got.Code != seam.CodeGoalTagUnconfirmed || !strings.Contains(got.Message, "could not be confirmed") || got.CauseType != seam.RefusalPolicyHold {
		t.Fatalf("goal tag wire refusal = %+v", got)
	}
	if authority.got.JobID != "run" || authority.got.GoalID != "goal" || authority.got.PrincipalID != "principal" || authority.got.OperationID == "" {
		t.Fatalf("host-stamped tag scope = %+v", authority.got)
	}
}
