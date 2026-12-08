package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the witnessed 2026-11-04 failure: one turn created a goal and then
// started a background job, the job was not the goal's child, and the goal
// continued every few seconds with nothing to wait on until it was stopped.
// The creating turn is adopted at the create revision, so the job links and
// the turn's own boundary parks the goal on it.
func TestJobStartedInTheCreatingTurnIsTheGoalsChild(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	selected, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op1", PrincipalID: "p1",
		StandingAgentID: "a1", ConversationID: "c1", WorkRole: "primary"})
	if err != nil || selected.Selected || selected.Reason != "no_active_goal" {
		t.Fatalf("turn before its goal exists: %v %+v", err, selected)
	}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1", SourceConversationID: "c1",
		SourceOperationID: "op1", SourceHumanMessageID: "m1", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "wait for the job", Steps: []seam.GoalStep{{Text: "wait", Status: seam.GoalStepInProgress}},
		Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, agent)
	if err != nil {
		t.Fatal(err)
	}
	now, err := store.GoalExecutionForOperation(ctx, "op1")
	if err != nil || !now.Selected || now.Snapshot.GoalID != created.GoalID || now.Snapshot.GoalRevision != created.Revision {
		t.Fatalf("creating turn after the create: %v %+v, want it under goal %s at revision %d", err, now, created.GoalID, created.Revision)
	}
	job := seam.JobTarget{JobID: "job1", JobAttemptID: "attempt1"}
	retainCommandFixture(t, h, job)
	linked, found, err := store.LinkGoalChildJobToParentOperation(ctx, "op1", job)
	if err != nil || !found || linked.GoalID != created.GoalID || linked.GoalRevision != created.Revision {
		t.Fatalf("job started later in the creating turn: found=%v err=%v %+v", found, err, linked)
	}
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: %v", err)
	}
	d, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "op1",
		OutstandingChildWork: page.Goals[0].ChildWorkOrigins})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitChildren || d.ContinuationCommand != "" {
		t.Fatalf("creating turn's boundary with the job running: %v %s continuation=%q, want await_children", err, d.Outcome, d.ContinuationCommand)
	}
}
