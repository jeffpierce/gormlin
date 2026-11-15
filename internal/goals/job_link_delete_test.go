package goals

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The deletion guard scans goals, then another owner links this exact attempt
// before removal. The revision must reject the stale absence proof.
func TestCommandDeleteRacingGoalLink(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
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
	job, _, err := h.Jobs.ReadRetained("job")
	if err != nil {
		t.Fatal(err)
	}
	job.State = "done"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	svc := joblifecycle.New(h.Jobs, nil)
	if err = svc.Register("command", joblifecycle.Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard("command", func(ctx context.Context, job jobfiles.Job) error {
		return VerifyCommandJobDisposition(ctx, h.Jobs, job)
	}); err != nil {
		t.Fatal(err)
	}
	linkDuringCheck := "tag"
	if err = svc.RegisterDeleteGuard("command", func(ctx context.Context, job jobfiles.Job) error {
		if linkDuringCheck == "" {
			return nil
		}
		if linkDuringCheck == "admission" {
			_, found, err := store.LinkGoalChildJobToParentOperation(ctx, "parent", seam.JobTarget{JobID: "background", JobAttemptID: "attempt"})
			if err != nil {
				return err
			}
			if !found {
				t.Fatal("goal-bound admission was not linked")
			}
			return nil
		}
		_, added, err := store.TagGoalChildJob(ctx, goal.GoalID, target, "tag")
		if err != nil {
			return err
		}
		if !added {
			t.Fatal("goal link was not added")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete("job", "operator"); err == nil || !strings.Contains(err.Error(), "owner work changed") {
		t.Fatalf("deletion accepted an outdated goal scan: %v", err)
	}
	if _, _, err = h.Jobs.ReadRetained("job"); err != nil {
		t.Fatalf("linked command was lost: %v", err)
	}
	linkDuringCheck = ""
	if err = svc.Delete("job", "operator"); err == nil || !strings.Contains(err.Error(), "retains this command job") {
		t.Fatalf("linked command was deleted without continuation proof: %v", err)
	}
	other := seam.JobTarget{JobID: "other", JobAttemptID: "other-attempt"}
	retainCommandFixture(t, h, other)
	job, _, err = h.Jobs.ReadRetained("other")
	if err != nil {
		t.Fatal(err)
	}
	job.State = "done"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = svc.Delete("other", "operator"); err != nil {
		t.Fatalf("verified unlinked job refused: %v", err)
	}
	if _, _, err = store.TagGoalChildJob(ctx, goal.GoalID, other, "late-tag"); err == nil {
		t.Fatal("a stale tag linked a deleted command job")
	}
	if selected, captureErr := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: "a", ConversationID: "c", WorkRole: "primary"}); captureErr != nil || !selected.Selected {
		t.Fatalf("capture goal-bound operation: %+v %v", selected, captureErr)
	}
	background := seam.JobTarget{JobID: "background", JobAttemptID: "attempt"}
	retainCommandFixture(t, h, background)
	job, _, err = h.Jobs.ReadRetained("background")
	if err != nil {
		t.Fatal(err)
	}
	job.State = "done"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	linkDuringCheck = "admission"
	if err = svc.Delete("background", "operator"); err == nil || !strings.Contains(err.Error(), "owner work changed") {
		t.Fatalf("deletion accepted an outdated scan after goal-bound admission: %v", err)
	}
	if _, _, err = h.Jobs.ReadRetained("background"); err != nil {
		t.Fatalf("admitted command was lost: %v", err)
	}
}
