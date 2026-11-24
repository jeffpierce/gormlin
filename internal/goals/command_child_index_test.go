package goals

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The index a caller reads once for a batch of deletions answers exactly what the per-deletion scan answers.
func TestCommandChildIndexAgreesWithTheScan(t *testing.T) {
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
	linked, free := seam.JobTarget{JobID: "linked", JobAttemptID: "attempt"}, seam.JobTarget{JobID: "free", JobAttemptID: "attempt"}
	retainCommandFixture(t, h, linked)
	retainCommandFixture(t, h, free)
	if _, added, tagErr := store.TagGoalChildJob(ctx, goal.GoalID, linked, "tag"); tagErr != nil || !added {
		t.Fatalf("goal link: added=%v %v", added, tagErr)
	}
	idx, err := BuildCommandChildren(ctx, h.Jobs)
	if err != nil || len(idx) != 1 || idx["linked"].GoalID != string(goal.GoalID) {
		t.Fatalf("index %+v %v", idx, err)
	}
	for _, target := range []seam.JobTarget{linked, free} {
		job, _, readErr := h.Jobs.ReadRetained(string(target.JobID))
		if readErr != nil {
			t.Fatal(readErr)
		}
		scanned := VerifyCommandJobDisposition(ctx, h.Jobs, job)
		indexed := VerifyCommandJobDisposition(WithCommandChildren(ctx, idx), h.Jobs, job)
		if (scanned == nil) != (indexed == nil) || (scanned != nil && !strings.Contains(indexed.Error(), "retains this command job as child work")) {
			t.Fatalf("%s: scan says %v, index says %v", target.JobID, scanned, indexed)
		}
	}
}
