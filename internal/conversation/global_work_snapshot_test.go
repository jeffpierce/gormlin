package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type globalWorkActivityProbe struct {
	calls int
	work  []seam.ActiveWorkItem
}

func (p *globalWorkActivityProbe) ReadActiveWork(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{}, nil
}

func (p *globalWorkActivityProbe) ReadAgentWork(context.Context, seam.OpaqueID) (seam.AgentActivitySnapshot, error) {
	return seam.AgentActivitySnapshot{}, nil
}

func (p *globalWorkActivityProbe) ReadAllAgentWork(context.Context) (seam.AgentActivitySnapshot, error) {
	p.calls++
	return seam.AgentActivitySnapshot{Available: true, Operations: p.work}, nil
}

// The work count is one read of the message owner's registry for every agent:
// running, queued and cancelling turns are running work, operator waits are
// holds, and every counted operation is listed.
func TestGlobalWorkCountsOneHostWideActivityRead(t *testing.T) {
	probe := &globalWorkActivityProbe{work: []seam.ActiveWorkItem{
		{OperationID: "a-one", StandingAgentID: "a", ConversationID: "a-conversation", State: seam.ActiveWorkRunning},
		{OperationID: "b-one", StandingAgentID: "b", ConversationID: "b-conversation", State: seam.ActiveWorkQueued},
		{OperationID: "b-two", StandingAgentID: "b", ConversationID: "b-conversation", State: seam.ActiveWorkOperatorWait},
	}}
	store := &Store{activityReader: probe}
	activity := store.readGlobalWorkActivity(context.Background())
	running, holds, unobserved, observed := observeActivity(activity)
	if probe.calls != 1 {
		t.Fatalf("activity reads = %d, want one host-wide read", probe.calls)
	}
	if running != 2 || holds != 1 || unobserved != 0 || len(observed) != 3 || len(activity.issues) != 0 {
		t.Fatalf("running=%d holds=%d unobserved=%d observed=%d issues=%v, want 2/1/0/3/none", running, holds, unobserved, len(observed), activity.issues)
	}
}
