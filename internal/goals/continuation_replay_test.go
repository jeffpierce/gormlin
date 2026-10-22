package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContinuationBoundaryReplayRequiresSameEvidence(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	goal := applyActivation(t, store, "", 0, seam.GoalCreate, activationCaller(seam.GoalActorOperator))
	observation := seam.GoalContinuationObservation{
		GoalID: goal.GoalID, GoalRevision: goal.Revision, BoundaryOperationID: "completed-operation",
		ObservedAt: time.Now().UTC(),
	}

	first, err := store.EvaluateGoalBoundary(ctx, observation)
	if err != nil {
		t.Fatal(err)
	}
	replay := observation
	replay.ObservedAt = observation.ObservedAt.Add(time.Minute)
	second, err := store.EvaluateGoalBoundary(ctx, replay)
	if err != nil || second.DecisionID != first.DecisionID {
		t.Fatalf("exact boundary replay did not return the original decision: first=%+v second=%+v err=%v", first, second, err)
	}

	conflict := replay
	conflict.PendingInboxItemIDs = []seam.OpaqueID{"new-input"}
	if _, err = store.EvaluateGoalBoundary(ctx, conflict); err == nil {
		t.Fatal("same boundary operation accepted different inbox evidence")
	}
}
