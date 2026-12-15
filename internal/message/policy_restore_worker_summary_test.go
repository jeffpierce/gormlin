package message

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A DAG worker's summary, parked while its source holds a steer from its
// former parent, requalifies after restore. The parent is quoted as an ordinary
// agent (inbox:agent); there is no delegator author.
func TestRestoredWorkerSummaryWithParentSteerRequalifies(t *testing.T) {
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	resolver := &fakeResolver{ref: "cred"}
	a := newTestAuthority(t, store, &fakeAdapter{}, resolver, nil)
	cmd := newTestCommand("conversation", "head", 1)
	op := &opState{operationID: seam.NewOpaqueID(), configRevision: seam.ConfigRevisionString("test-revision-1"), requestSettings: &seam.ModelRequestSettings{MaxTokens: 1024}}
	// A queued steer has no grant on its command. Admission recovered the
	// worker's assigned checkout from the conversation.
	const checkout = "/worktrees/second/command-bbbb-a1"
	accepted := &seam.Accepted{Envelope: seam.Envelope{OperationID: op.operationID, ConfigRevision: op.configRevision},
		Workspace: &seam.AcceptedWorkspace{Path: "."}, RequestSettings: op.requestSettings, SelectedBinding: testBinding(),
		ConversationID: cmd.ConversationID, OperatorGrant: &seam.OperatorGrantSnapshot{ExecutionWorkspaceRoot: checkout}}
	job := &dispatchJob{op: op, cmd: cmd, binding: testBinding(), policyAccepted: accepted}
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
	sent := seam.DispatchRequest{Command: cmd, History: history, WorkingTurns: job.working, Binding: testBinding(), AssignedWorktree: checkout}
	plan, err := contextplan.Prepare(sent, nil, 1, contextplan.SourceViewAttributed)
	if err != nil || !strings.Contains(plan.Source, `"author":"inbox:agent"`) || strings.Contains(plan.Source, "delegator") {
		t.Fatalf("live source does not quote the parent's steer as inbox:agent: %v", err)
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
	preparedPending, err := contextplan.Project(pending, nil)
	if err != nil {
		t.Fatal(err)
	}
	job.policyStream = &sequencedSink{streamID: seam.NewOpaqueID()}
	job.policyOuterRequest = &sent
	park := seam.NewOpaqueID()
	preparation, err := a.preparePolicyPark(job, park, preparedPending, pending)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	home, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	holds := conversation.NewStore(home, log)
	if err = holds.EnableTranscriptFiles(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	holds.SetCurrentEndpoint(seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()})
	view := seam.UsageAttemptView{Outcome: "held", Reason: "request_limit", Attribution: seam.UsageAttribution{
		AttemptID: park, OperationID: op.operationID, ConversationID: cmd.ConversationID, AdmittedAt: time.Now().UTC()}}
	ctx := context.Background()
	if err = holds.FinalizePolicyAdmission(ctx, view, preparation); err != nil {
		t.Fatal(err)
	}
	claim, err := holds.ClaimPolicyPark(ctx, op.operationID, park)
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodePolicyCheckpoint(claim.Checkpoint)
	if err != nil || state.Summary == nil {
		t.Fatalf("summary missing on claim: %v, %v", err, state.summaryDiscarded)
	}
	job, err = restoredPolicyJob(claim, state, seam.PolicyParkRuntime{WorkingTurns: job.working}, &fakeSink{})
	if err != nil {
		t.Fatal(err)
	}
	job.provider.resolver = resolver
	cursor := *state.Summary
	// Restore as runPolicyRestore and resumePolicySummary do, up to requalification.
	{
		req, err := a.reconstructPolicyRequest(context.Background(), job, state)
		if err != nil {
			t.Fatalf("reconstructPolicyRequest: %v", err)
		}
		restored, err := restorePolicyRequest(*state.Outer, req)
		if err != nil {
			t.Fatal(err)
		}
		if restored.AssignedWorktree != checkout {
			t.Fatalf("lost worker checkout on restore: %q", restored.AssignedWorktree)
		}
		reprojected, err := contextplan.Project(restored, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = requalifyPolicySummarySource(cursor, state, restored, reprojected, nil, cursor.KeepTailTokens, job); err != nil {
			t.Fatalf("restored worker summary did not requalify: %v", err)
		}
	}
}
