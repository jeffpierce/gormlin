package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreRequestFor reconstructs the request a restored job would send, over a
// fake store whose accepted history is the checkpointed canonical one.
func restoreRequestFor(t *testing.T, origin *seam.AcceptedOrigin) seam.DispatchRequest {
	t.Helper()
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	resolver := &fakeResolver{ref: "cred"}
	a := newTestAuthority(t, store, &fakeAdapter{}, resolver, nil)
	cmd := newTestCommand("conversation", "head", 1)
	cmd.Origin = origin
	op := &opState{operationID: seam.NewOpaqueID(), configRevision: seam.ConfigRevisionString("test-revision-1"), requestSettings: &seam.ModelRequestSettings{MaxTokens: 1024}}
	job := &dispatchJob{op: op, cmd: cmd, binding: testBinding(), policyAccepted: &seam.Accepted{}}
	job.provider.resolver = resolver
	history, failure := a.loadDispatchHistory(context.Background(), &job.cmd, false, a.logWith(op.operationID, op.traceID))
	if failure != nil {
		t.Fatalf("history: %v", *failure)
	}
	sent := seam.DispatchRequest{Command: cmd, History: history, Binding: testBinding()}
	captured := capturePolicyRequest(sent)
	state := policyCheckpointState{Canonical: captured, Pending: captured}
	req, err := a.reconstructPolicyRequest(context.Background(), job, state)
	if err != nil {
		t.Fatalf("reconstructPolicyRequest: %v", err)
	}
	return req
}

func TestRestoredRequestCarriesDelegatingParent(t *testing.T) {
	dag := seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1", StandingAgentID: "parent-agent", ConversationID: "parent-conv"}
	if got := restoreRequestFor(t, childOrigin("child", dag)).DelegatingParentStandingAgentID; got != "parent-agent" {
		t.Fatalf("worker conversation restored parent = %q, want parent-agent", got)
	}
	for name, origin := range map[string]*seam.AcceptedOrigin{"no origin": nil, "local-gui": {Kind: "local-gui"}} {
		if got := restoreRequestFor(t, origin).DelegatingParentStandingAgentID; got != "" {
			t.Fatalf("operator chat (%s) restored parent = %q, want empty", name, got)
		}
	}
}
