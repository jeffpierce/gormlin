package goals

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator's pause, resume and stop take no revision; an agent controls its own goal, and resumes an
// operator pause only on the operator's request in the turn.
func TestGoalControlsNeedNoRevisionAndAgentAuthority(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, successorTestResolver{}, slog.New(slog.DiscardHandler))
	coordinate := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "agent", HeadID: "head"}
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal"}
	own := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "principal", StandingAgentID: "agent"}
	asked := own
	asked.DirectHumanRequest, asked.SourceHumanMessageID = true, "human"
	other := own
	other.StandingAgentID = "other"
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: "x", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coordinate}}}, op)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	apply := func(action seam.GoalAction, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
		n++
		return s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(strings.Repeat("c", n)), Action: action, GoalID: created.GoalID}, caller)
	}
	expect := func(what string, r seam.GoalReceipt, err error, want seam.GoalState) {
		t.Helper()
		if err != nil || r.State != want {
			t.Fatalf("%s: state %q err %v, want %q", what, r.State, err, want)
		}
	}
	refuse := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: was allowed", what)
		}
	}
	r, err := apply(seam.GoalPause, op)
	expect("operator pause without revision", r, err, seam.GoalPaused)
	_, err = apply(seam.GoalResume, own)
	refuse("agent resume of the operator's pause", err)
	_, err = apply(seam.GoalResume, other)
	refuse("another agent's resume", err)
	r, err = apply(seam.GoalResume, asked)
	expect("agent resume on the operator's request", r, err, seam.GoalActive)
	r, err = apply(seam.GoalPause, own)
	expect("agent pauses its own goal", r, err, seam.GoalPaused)
	if r.ActorAgentID != "agent" {
		t.Fatalf("pause did not record which agent made it: %+v", r)
	}
	_, err = apply(seam.GoalPause, other)
	refuse("another agent's pause", err)
	r, err = apply(seam.GoalResume, own)
	expect("agent resumes its own pause", r, err, seam.GoalActive)
	r, err = apply(seam.GoalStop, own)
	expect("agent stops its own goal", r, err, seam.GoalStopped)
	_, err = apply(seam.GoalResume, op)
	refuse("resume of a stopped goal (final)", err)
}

// While a Stop is in flight the goal's file still reads Active; a turn ending must not continue it.
func TestBoundaryDuringStopDoesNotContinue(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, successorTestResolver{}, slog.New(slog.DiscardHandler))
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal"}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: "x", Target: seam.GoalTarget{StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "agent", HeadID: "head"}}}}, op)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginGoalStop(created.GoalID, op); err != nil {
		t.Fatal(err)
	}
	d, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "turn"})
	if err != nil || d.Outcome != seam.GoalBoundaryNotActive || d.Reason != "stopping" {
		t.Fatalf("boundary during stop: %+v err %v", d, err)
	}
	s.EndGoalStop(created.GoalID)
	if d, err = s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "turn2"}); err != nil || d.Reason == "stopping" {
		t.Fatalf("mark was not cleared: %+v err %v", d, err)
	}
}
