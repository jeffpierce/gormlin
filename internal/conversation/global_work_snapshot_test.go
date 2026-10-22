package conversation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type globalWorkActivityProbe struct {
	calls []seam.OpaqueID
	work  map[seam.OpaqueID][]seam.ActiveWorkItem
}

func (p *globalWorkActivityProbe) ReadActiveWork(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{}, nil
}

func (p *globalWorkActivityProbe) ReadAgentWork(_ context.Context, agent seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	p.calls = append(p.calls, agent)
	if agent == "missing" {
		return seam.AgentActivitySnapshot{}, errors.New("activity unavailable")
	}
	return seam.AgentActivitySnapshot{StandingAgentID: agent, Available: true, Operations: p.work[agent]}, nil
}

func TestGlobalWorkCandidatesDriveOneActivityReadPerAgent(t *testing.T) {
	endpoint := seam.SurfaceEndpoint{EndpointID: "host", PrincipalID: "principal", Generation: 1}
	candidates := []globalWorkCandidate{
		{operation: "b-one", conversation: "b-conversation", agent: "b", endpoint: endpoint},
		{operation: "b-two", conversation: "b-conversation", agent: "b", endpoint: endpoint},
		{operation: "a-one", conversation: "a-conversation", agent: "a", endpoint: endpoint},
		{operation: "unknown", conversation: "missing-conversation", agent: "missing", endpoint: endpoint},
	}
	probe := &globalWorkActivityProbe{work: map[seam.OpaqueID][]seam.ActiveWorkItem{
		"a": {{OperationID: "a-one", StandingAgentID: "a", ConversationID: "a-conversation", State: seam.ActiveWorkRunning}},
		"b": {
			{OperationID: "b-one", StandingAgentID: "b", ConversationID: "b-conversation", State: seam.ActiveWorkRunning},
			{OperationID: "b-two", StandingAgentID: "b", ConversationID: "b-conversation", State: seam.ActiveWorkOperatorWait},
		},
	}}
	store := &Store{activityReader: probe, currentEndpoint: &endpoint}
	activity := store.readGlobalWorkActivity(context.Background(), globalWorkAgentIDs(candidates))
	running, holds, uncertain, observed := store.observeDispatch(candidates, activity)
	if !reflect.DeepEqual(probe.calls, []seam.OpaqueID{"a", "b", "missing"}) {
		t.Fatalf("activity calls = %v, want one ordered read per candidate agent", probe.calls)
	}
	if running != 2 || holds != 1 || uncertain != 1 || len(observed) != 3 {
		t.Fatalf("running=%d holds=%d uncertain=%d observed=%d, want 2/1/1/3", running, holds, uncertain, len(observed))
	}
}
