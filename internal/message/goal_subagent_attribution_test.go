package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// jobsRunSource answers like the Jobs store: the worker's run was submitted by
// the caller operation the test names.
type jobsRunSource struct {
	sources map[seam.OpaqueID]seam.DAGGoalSource
}

func (j jobsRunSource) ReadDAGGoalSource(_ context.Context, worker seam.DAGWorkerIdentity) (seam.DAGGoalSource, error) {
	return j.sources[worker.OperationID], nil
}

// The message authority's own goal capture and usage write, wired to the real
// goal runtime and store: the operations a goal's turn starts (a spawned child,
// a Jobs worker, a grandchild) carry the parent goal's snapshot, and their
// provider requests become the parent goal's delegated usage.
func TestSubagentRequestsAreTheParentGoalsUsage(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := goalruntime.New(goals.NewStore(h, sameTarget{}, nil), nil)
	jobs := jobsRunSource{sources: map[seam.OpaqueID]seam.DAGGoalSource{}}
	a := New(Config{GoalExecutions: runtime, GoalContinuations: runtime, GoalUsage: runtime, DAGGoalSources: jobs, Classifier: fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionInt(1), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(a.Close)

	coord := seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "lead", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "ship the pilot", Target: seam.GoalTarget{StandingAgentID: "lead", Original: coord}}
	created, err := runtime.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := seam.AttachmentCoordinate{}
	endpoint.Endpoint.PrincipalID = "p1"
	// operation runs the authority's goal capture for an accepted operation and
	// writes one provider request under whatever it selected.
	operation := func(op, agent, conversation seam.OpaqueID, work *seam.AcceptedWorkOrigin) *seam.GoalExecutionSnapshot {
		t.Helper()
		cmd := seam.SendCommand{StandingAgentID: agent, ConversationID: conversation, Origin: &seam.AcceptedOrigin{AttachmentCoordinate: endpoint, Kind: "work", Work: work}}
		if work == nil {
			cmd.Origin.Kind = "local-gui"
		}
		job := &dispatchJob{cmd: cmd, op: &opState{operationID: op, configRevision: seam.ConfigRevisionInt(1)}}
		a.captureGoalExecution(ctx, job, a.logWith(op, ""))
		if job.op.goalCaptureErr != nil {
			t.Fatalf("%s: goal capture failed: %v", op, job.op.goalCaptureErr)
		}
		a.attributeGoalUsage(ctx, job, "attempt-"+op)
		return job.op.goalExecution
	}
	spawn := func(parent *seam.GoalExecutionSnapshot, origin seam.OpaqueID) {
		t.Helper()
		if _, found, err := runtime.LinkGoalChildOriginToParentOperation(ctx, parent.OperationID, origin); err != nil || !found {
			t.Fatalf("link %s: %v found=%v", origin, err, found)
		}
		if err := runtime.ActivateGoalChild(ctx, *parent, origin, func() error { return nil }); err != nil {
			t.Fatalf("enroll %s: %v", origin, err)
		}
	}
	childOf := func(parentOp, origin seam.OpaqueID) *seam.AcceptedWorkOrigin {
		return &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: "admission-" + origin, InvocationID: "invocation-" + origin, OriginKind: "child",
			Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: parentOp}}
	}

	lead := operation("op-lead", "lead", "goal-conversation", nil)
	if lead == nil || lead.GoalID != created.GoalID || lead.WorkRole != "primary" {
		t.Fatalf("the goal's own turn: %+v", lead)
	}
	spawn(lead, "origin-child")
	child := operation("op-child", "helper", "child-conversation", childOf("op-lead", "origin-child"))
	jobs.sources["op-worker"] = seam.DAGGoalSource{RunID: "run1", TaskID: "task1", AttemptID: "task-attempt-1", WorkOriginID: "origin-worker", OperationID: "op-worker",
		PrincipalID: "p1", CallerOperationID: "op-lead", CallerToolCallID: "call-1", ParentConversationID: "goal-conversation", ParentStandingAgentID: "lead"}
	worker := operation("op-worker", "lead", "worker-conversation", &seam.AcceptedWorkOrigin{WorkOriginID: "origin-worker", OriginKind: "child",
		Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run1"}})
	if child == nil {
		t.Fatal("the spawned child selected no goal")
	}
	spawn(child, "origin-grandchild")
	grandchild := operation("op-grandchild", "helper", "grandchild-conversation", childOf("op-child", "origin-grandchild"))
	for name, s := range map[string]*seam.GoalExecutionSnapshot{"child": child, "Jobs worker": worker, "grandchild": grandchild} {
		if s == nil || s.GoalID != created.GoalID || s.WorkRole != "delegated" {
			t.Fatalf("%s selected %+v, want the parent goal as delegated work", name, s)
		}
	}

	page, err := runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "lead", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read: %v", err)
	}
	roles := map[seam.OpaqueID]string{}
	for _, m := range page.Goals[0].UsageMemberships {
		roles[m.AttemptID] = m.WorkRole
	}
	want := map[seam.OpaqueID]string{"attempt-op-lead": "primary", "attempt-op-child": "delegated", "attempt-op-worker": "delegated", "attempt-op-grandchild": "delegated"}
	if len(roles) != len(want) {
		t.Fatalf("goal usage %v, want %v", roles, want)
	}
	for id, role := range want {
		if roles[id] != role {
			t.Fatalf("goal usage %v, want %v", roles, want)
		}
	}
}
