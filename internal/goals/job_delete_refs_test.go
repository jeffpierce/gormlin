package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A finished command job a goal tagged deletes on request (gormlin:189), and the
// goal still lists it by id: the references reader names that goal.
func TestGoalTaggedCommandJobDeletes(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
	goal, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	retainCommandFixture(t, h, target)
	if _, added, err := store.TagGoalChildJob(ctx, goal.GoalID, target, "tag"); err != nil || !added {
		t.Fatalf("tag: added=%v %v", added, err)
	}
	job, _, err := h.Jobs.ReadRetained("job")
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	svc := joblifecycle.New(h.Jobs, nil)
	if err = svc.Register("command", joblifecycle.Uncached{}); err != nil {
		t.Fatal(err)
	}
	svc.SetDeleteReferences(func(ctx context.Context, job jobfiles.Job) ([]string, error) {
		return JobReferences(ctx, h.Jobs, job.ID)
	})
	if err = svc.Delete("job", "operator"); err != nil {
		t.Fatalf("goal-tagged finished job was refused: %v", err)
	}
	if _, _, err = h.Jobs.ReadRetained("job"); !jobfiles.IsMissing(err) {
		t.Fatalf("job file remains: %v", err)
	}
	refs, err := JobReferences(ctx, h.Jobs, "job")
	if err != nil || len(refs) != 1 || refs[0] != string(goal.GoalID) {
		t.Fatalf("references after delete: %v %v", refs, err)
	}
	runs, _, err := store.ChildJobRuns(ctx, goal.GoalID, seam.MaxGoalRuns)
	if err != nil || len(runs) != 1 || runs[0].RunID != "job" {
		t.Fatalf("goal view after delete: %+v %v", runs, err)
	}
}
