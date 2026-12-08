package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRepeatedPrimaryTurnFailure(t *testing.T) {
	failure := &seam.GoalTurnFailure{Code: "ERR-X", Cause: "the actual cause"}
	g := &goal{}
	if repeatedTurnFailure(g, failure) {
		t.Fatal("first failure blocked")
	}
	g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{BoundaryOperationID: "first", TurnFailure: failure})
	if !repeatedTurnFailure(g, failure) {
		t.Fatal("identical failure did not block")
	}
	if repeatedTurnFailure(g, &seam.GoalTurnFailure{Code: failure.Code, Cause: "different"}) {
		t.Fatal("different cause blocked")
	}
	for _, status := range []string{"429", "503"} {
		if repeatedTurnFailure(g, &seam.GoalTurnFailure{Code: failure.Code, Cause: failure.Cause, ProviderStatus: status}) {
			t.Fatalf("paced status %s blocked", status)
		}
	}
	if repeatedTurnFailure(g, &seam.GoalTurnFailure{Code: failure.Code, Cause: failure.Cause, ProviderStatus: "200", PacingRequired: true, Paced: true}) {
		t.Fatal("paced in-band server failure blocked as an ordinary repeated error")
	}
	g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{BoundaryOperationID: "success"})
	if repeatedTurnFailure(g, failure) {
		t.Fatal("success did not reset previous turn")
	}
}

func TestGoalTurnFailurePersistsAndReplays(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}}, Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	failure := &seam.GoalTurnFailure{Code: "ERR-X", Cause: "actual cause"}
	first := seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "op1", TurnFailure: failure}
	d, err := s.EvaluateGoalBoundary(ctx, first)
	if err != nil || d.ContinuationCommand == "" {
		t.Fatalf("first failure: %+v %v", d, err)
	}
	replay, err := s.EvaluateGoalBoundary(ctx, first)
	if err != nil || replay.DecisionID != d.DecisionID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	s = NewStore(h, originalTarget{}, nil)
	second, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "op2", TurnFailure: failure})
	if err != nil || second.Reason != "repeated_primary_failure" || second.ContinuationCommand != "" {
		t.Fatalf("repeated failure: %+v %v", second, err)
	}
	g, err := s.load(created.GoalID)
	if err != nil || g.body.Blocker == nil || g.body.Blocker.Cause != failure.Cause {
		t.Fatalf("saved blocker: %+v %v", g, err)
	}
}
