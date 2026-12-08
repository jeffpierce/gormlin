package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type originalTarget struct{}

func (originalTarget) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original,
		SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}, nil
}

// Protects the witnessed 2026-11-02 failure: a goal whose agent started a
// background command job ran a paid turn every few seconds while it polled.
// While a linked job runs the goal parks; its end continues the goal once.
func TestRunningChildJobParksGoalAndItsEndContinuesOnce(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "wait for the job", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op1", PrincipalID: "p1",
		StandingAgentID: "a1", ConversationID: "c1", WorkRole: "primary"})
	if err != nil || !captured.Selected {
		t.Fatalf("goal turn capture: %v %+v", err, captured)
	}
	job := seam.JobTarget{JobID: "job1", JobAttemptID: "attempt1"}
	retainCommandFixture(t, h, job)
	if _, found, err := store.LinkGoalChildJobToParentOperation(ctx, "op1", job); err != nil || !found {
		t.Fatalf("link job to goal turn: found=%v err=%v", found, err)
	}
	if _, _, err := store.LinkGoalChildJobToParentOperation(ctx, "op1", seam.JobTarget{JobID: "job1", JobAttemptID: "other"}); err == nil {
		t.Fatal("a job linked with other provenance must be refused, not relinked")
	}
	boundary := func(operation, command seam.OpaqueID) seam.GoalContinuationDecision {
		t.Helper()
		page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
		if err != nil || len(page.Goals) != 1 {
			t.Fatalf("read goal: %v", err)
		}
		d, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: operation,
			BoundaryCommandID: command, OutstandingChildWork: page.Goals[0].ChildWorkOrigins})
		if err != nil {
			t.Fatalf("boundary: %v", err)
		}
		return d
	}
	if d := boundary("op1", ""); d.Outcome != seam.GoalBoundaryAwaitChildren || d.ContinuationCommand != "" {
		t.Fatalf("turn end with the job running: %s continuation=%q, want await_children and no new turn", d.Outcome, d.ContinuationCommand)
	}
	ended, found, err := store.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now())
	if err != nil || !found || !ended.Recorded || !ended.Continue {
		t.Fatalf("job end on a parked goal: found=%v err=%v %+v", found, err, ended)
	}
	if again, _, err := store.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now()); err != nil || again.Recorded || again.Continue {
		t.Fatalf("a repeated job end must not continue again: err=%v %+v", err, again)
	}
	first := boundary("", job.JobID)
	if first.Outcome != seam.GoalBoundaryContinueReady || first.ContinuationCommand == "" {
		t.Fatalf("job end boundary: %s, want one continuation", first.Outcome)
	}
	if second := boundary("", job.JobID); second.DecisionID != first.DecisionID || second.ContinuationCommand != first.ContinuationCommand {
		t.Fatalf("the job end boundary decided twice: %s then %s", first.DecisionID, second.DecisionID)
	}
}
