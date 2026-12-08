package goals

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildJobWakeDispositionSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
	goal, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: "a", ConversationID: "c", WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	job := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	retainCommandFixture(t, h, job)
	if _, found, err := s.LinkGoalChildJobToParentOperation(ctx, "parent", job); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	decision, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}})
	if err != nil || decision.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("await: %+v %v", decision, err)
	}
	outcome, found, err := s.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now())
	if err != nil || !found || !outcome.Continue {
		t.Fatalf("terminal: %+v %v", outcome, err)
	}
	s = NewStore(h, originalTarget{}, nil)
	pending, err := s.PendingChildJobWakes(ctx)
	if err != nil || len(pending) != 1 || pending[0].Phase != "pending" || pending[0].Job != job {
		t.Fatalf("reopened pending: %+v %v", pending, err)
	}
	if err = s.StartChildJobWake(ctx, goal.GoalID, job); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, originalTarget{}, nil)
	if err = s.StartChildJobWake(ctx, goal.GoalID, job); err != nil {
		t.Fatalf("started without decision must be recoverable: %v", err)
	}
	decision, err = s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryCommandID: job.JobID})
	if err != nil || decision.Outcome != seam.GoalBoundaryContinueReady || decision.ContinuationCommand == "" {
		t.Fatalf("child boundary: %+v %v", decision, err)
	}
	if err = s.StartChildJobWake(ctx, goal.GoalID, job); err == nil {
		t.Fatal("started a second boundary after decision")
	}
	pending, err = s.PendingChildJobWakes(ctx)
	if err != nil || len(pending) != 1 || pending[0].Decision == nil {
		t.Fatalf("saved decision: %+v %v", pending, err)
	}
	if err = s.RestoreChildJobWakeBinding(ctx, pending[0], decision.DecisionID, "item", decision.ContinuationCommand); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreChildJobWakeBinding(ctx, pending[0], decision.DecisionID, "different", decision.ContinuationCommand); err == nil {
		t.Fatal("replaced exact inbox identity")
	}
	if err = s.FinishChildJobWake(ctx, goal.GoalID, job); err != nil {
		t.Fatal(err)
	}
	pending, err = NewStore(h, originalTarget{}, nil).PendingChildJobWakes(ctx)
	if err != nil || len(pending) != 1 || pending[0].Phase != "finished" {
		t.Fatalf("queued wake was lost from cold recovery: %+v %v", pending, err)
	}
	legacy, err := s.load(goal.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	legacy.body.Children[0].JobWake = nil
	if err = s.save(legacy); err != nil {
		t.Fatal(err)
	}
	pending, err = NewStore(h, originalTarget{}, nil).PendingChildJobWakes(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("legacy outcome was guessed into a wake: %+v %v", pending, err)
	}
}

func TestChildJobWakeRecoveryReportsUnreadableGoal(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Files.WriteJSON("jobs/goal/broken.json", jobfiles.Job{ID: "broken", Kind: "goal", State: "done", Body: json.RawMessage(`"invalid"`)}); err != nil {
		t.Fatal(err)
	}
	if _, err = NewStore(h, nil, nil).PendingChildJobWakes(context.Background()); err == nil {
		t.Fatal("unreadable retained goal was skipped")
	}
}
