package goalruntime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func mustPendingChildWakes(t *testing.T, r *Runtime) []goals.ChildJobWakeCandidate {
	t.Helper()
	listed, err := r.store.PendingChildJobWakes(context.Background())
	if err != nil {
		t.Fatalf("no goal's wakes can be read: %v", err)
	}
	return listed
}

// addGoalWithEndedJob adds a second goal, in its own chat, whose job ended and whose wake is still to be delivered.
func addGoalWithEndedJob(t *testing.T, r *Runtime, c *conversation.Store, h *homes.Homes) seam.OpaqueID {
	t.Helper()
	ctx, job := context.Background(), seam.JobTarget{JobID: "other-job", JobAttemptID: "other-attempt"}
	created, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "other"}, Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	chat := created.Conversation
	goal, err := r.store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "other", Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: "wait too", Target: seam.GoalTarget{StandingAgentID: chat.StandingAgentID, Original: chat}}},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "other-parent", PrincipalID: "p", StandingAgentID: chat.StandingAgentID, ConversationID: chat.ConversationID, WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]seam.JobRecord{"record": {JobTarget: job, State: seam.JobTerminal, Outcome: seam.JobSucceeded}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(job.JobID), Kind: "command", State: jobfiles.StateDone, Body: body}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := r.store.LinkGoalChildJobToParentOperation(ctx, "other-parent", job); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	if _, err = r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "other-parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}}); err != nil {
		t.Fatal(err)
	}
	if out, found, err := r.store.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now()); err != nil || !found || !out.Continue {
		t.Fatalf("other job end: %+v %v %v", out, found, err)
	}
	return goal.GoalID
}
