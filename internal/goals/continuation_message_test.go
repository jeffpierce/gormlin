package goals

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContinuationMessageBoundedAndStableAcrossGoalEdits(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "Verify\nthe release " + strings.Repeat("😀", 130),
		Target: seam.GoalTarget{StandingAgentID: coord.StandingAgentID, Original: coord}}
	for i := 1; i <= 5; i++ {
		spec.Steps = append(spec.Steps,
			seam.GoalStep{Text: fmt.Sprintf("Running %d %s", i, strings.Repeat("界", 100)), Status: seam.GoalStepInProgress},
			seam.GoalStep{Text: fmt.Sprintf("Pending %d %s", i, strings.Repeat("界", 100)), Status: seam.GoalStepPending})
	}
	spec.Steps = append(spec.Steps, seam.GoalStep{Text: "Already finished", Status: seam.GoalStepDone})
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply,
		CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: created.GoalID,
		GoalRevision: created.Revision, CommandID: "report", Action: seam.GoalProgressAction,
		Progress: &seam.GoalProgress{Summary: "Prior report " + strings.Repeat("界", 250)}}, caller)
	if err != nil {
		t.Fatal(err)
	}
	decision, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID,
		GoalRevision: report.Revision, BoundaryOperationID: "turn"})
	if err != nil || decision.Outcome != seam.GoalBoundaryContinueReady {
		t.Fatalf("continuation decision = %s, error = %v", decision.Outcome, err)
	}
	first, err := store.ContinuationMessage(decision)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(first) || len(first) > 2304 ||
		strings.Count(first, "\n- 2 more omitted.") != 2 || strings.Count(first, "…") != 8 ||
		!strings.Contains(first, "Goal objective: Verify the release ") ||
		strings.Contains(first, "Running 4") || strings.Contains(first, "Pending 4") || strings.Contains(first, "Already finished") {
		t.Fatalf("unexpected bounded continuation (%d bytes):\n%s", len(first), first)
	}
	if _, err = store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: created.GoalID,
		GoalRevision: report.Revision, CommandID: "later", Action: seam.GoalProgressAction,
		Progress: &seam.GoalProgress{Summary: "Later report", StepUpdates: []seam.GoalStepUpdate{{Step: 1, Status: seam.GoalStepDone}}}}, caller); err != nil {
		t.Fatal(err)
	}
	retry, err := store.ContinuationMessage(decision)
	if err != nil || retry != first {
		t.Fatalf("retry changed after a goal edit: %v\n%s", err, retry)
	}
}
