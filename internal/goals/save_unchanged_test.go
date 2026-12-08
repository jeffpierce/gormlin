package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Recording what a goal already records does not rewrite its file; recording
// something new does.
func TestRecordingWhatIsAlreadyRecordedDoesNotRewriteTheGoal(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	spec := seam.GoalSpec{Objective: "keep", Target: seam.GoalTarget{StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"}}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	written := func() time.Time {
		t.Helper()
		job, err := h.Jobs.Read(string(created.GoalID))
		if err != nil {
			t.Fatal(err)
		}
		return job.UpdatedAt
	}
	observation := seam.GoalCancellationObservation{GoalID: created.GoalID, OperationID: "operation", State: "cancellation_observed", ObservedAt: time.Now().UTC()}
	if err = store.RecordGoalCancellation(ctx, observation); err != nil {
		t.Fatal(err)
	}
	first := written()
	time.Sleep(5 * time.Millisecond)
	for range 3 {
		if err = store.RecordGoalCancellation(ctx, observation); err != nil {
			t.Fatal(err)
		}
	}
	if again := written(); !again.Equal(first) {
		t.Fatalf("an unchanged goal was rewritten: %v then %v", first, again)
	}
	other := observation
	other.OperationID = "another operation"
	if err = store.RecordGoalCancellation(ctx, other); err != nil {
		t.Fatal(err)
	}
	if changed := written(); !changed.After(first) {
		t.Fatalf("a changed goal was not written: %v then %v", first, changed)
	}
}
