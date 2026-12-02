package message

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Prime item 5: a DAG worker's summary, parked while its source holds a steer
// from the delegating parent, requalifies after restore. The request comes from
// reconstructPolicyRequest (not the test), so the parent the attributed source
// needs ("delegator") must come back with it (policy_restore_dispatch.go:141).
func TestRestoredWorkerSummaryWithParentSteerRequalifies(t *testing.T) {
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	resolver := &fakeResolver{ref: "cred"}
	a := newTestAuthority(t, store, &fakeAdapter{}, resolver, nil)
	cmd := newTestCommand("conversation", "head", 1)
	cmd.Origin = childOrigin("child", seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1",
		StandingAgentID: "parent-agent", ConversationID: "parent-conv"})
	op := &opState{operationID: seam.NewOpaqueID(), configRevision: seam.ConfigRevisionString("test-revision-1"), requestSettings: &seam.ModelRequestSettings{MaxTokens: 1024}}
	job := &dispatchJob{op: op, cmd: cmd, binding: testBinding(), policyAccepted: &seam.Accepted{}}
	job.provider.resolver = resolver
	history, failure := a.loadDispatchHistory(context.Background(), &job.cmd, false, a.logWith(op.operationID, op.traceID))
	if failure != nil {
		t.Fatalf("history: %v", *failure)
	}
	steer := seam.WorkingTurnControlLink{InboxItemID: "steer", InboxOrigin: seam.InboxOriginAgent, InboxSourceRef: "parent-agent",
		Boundary: "tool_round", InboxDeliveryState: "delivered", InboxBlockCount: 1}
	work := strings.Repeat("worker progress note. ", 200)
	job.working = &seam.WorkingTurnSequence{Revision: 3, Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: cmd.Input},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent(work)},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("use the other table"), ControlLinks: []seam.WorkingTurnControlLink{steer}},
		{Sequence: 3, Role: seam.WorkingTurnAssistant, Content: seam.TextContent(work)},
	}}
	// The outer request as the live dispatch sent it (dispatch.go sets the parent).
	sent := seam.DispatchRequest{Command: cmd, History: history, WorkingTurns: job.working, Binding: testBinding(),
		DelegatingParentStandingAgentID: delegatingParentOf(cmd.Origin, a.logWith(op.operationID, op.traceID))}
	plan, err := contextplan.Prepare(sent, nil, 1, contextplan.SourceViewAttributed)
	if err != nil || !strings.Contains(plan.Source, `"author":"delegator"`) {
		t.Fatalf("live source does not name the parent's steer delegator (parent %q): %v", sent.DelegatingParentStandingAgentID, err)
	}
	projected, err := contextplan.Project(sent, nil)
	if err != nil {
		t.Fatal(err)
	}
	budget := contextSummaryBudget{Window: 200000, ProviderWindow: 200000, PreparationWindow: 200000, KeepTail: 1, FinalFitLimit: 100000, Scale: 1}
	const out = int64(512)
	pending, consumed, _, err := nextAttributedSummaryChunk(projected, "", plan.Source, 0, budget.inputLimit(out), out)
	if err != nil {
		t.Fatal(err)
	}
	if err = retainPolicySummaryCursor(job, plan, nil, pending, plan.Source, "", consumed, 0, budget, out, 0, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	cursor := roundTrip(t, *job.policySummary)
	preparedPending, err := contextplan.Project(pending, nil)
	if err != nil {
		t.Fatal(err)
	}
	outer := capturePolicyRequest(sent)
	state := policyCheckpointState{Canonical: capturePolicyRequest(pending), Pending: capturePolicyRequest(preparedPending), Outer: &outer, Summary: &cursor}
	// Restore as runPolicyRestore and resumePolicySummary do, up to requalification.
	restore := func(dropParent bool) (seam.OpaqueID, error) {
		req, err := a.reconstructPolicyRequest(context.Background(), job, state)
		if err != nil {
			t.Fatalf("reconstructPolicyRequest: %v", err)
		}
		if dropParent {
			req.DelegatingParentStandingAgentID = "" // what restore rebuilt before cb4209092
		}
		restored, err := restorePolicyRequest(*state.Outer, req)
		if err != nil {
			t.Fatal(err)
		}
		reprojected, err := contextplan.Project(restored, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = requalifyPolicySummarySource(cursor, state, restored, reprojected, nil, cursor.KeepTailTokens, job)
		return req.DelegatingParentStandingAgentID, err
	}
	if parent, err := restore(false); err != nil || parent != "parent-agent" {
		t.Fatalf("restored worker summary did not requalify (parent %q): %v", parent, err)
	}
	if _, err := restore(true); !isUnmatchedSummarySource(err) || !strings.Contains(err.Error(), "source digest differs") {
		t.Fatalf("without the parent the steer is not delegator and the source must differ: %v", err)
	}
}
