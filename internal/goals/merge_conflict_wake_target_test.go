package goals

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mergeWakeTestResolver func(context.Context, seam.OpaqueID, seam.OpaqueID, seam.ConversationCoordinate) (seam.GoalTarget, error)

func (f mergeWakeTestResolver) ResolveGoalTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return f(ctx, principal, standing, original)
}

func TestMergeConflictWakeTargetRechecksLiveStopAndSavedPause(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	var duringResolution func()
	s := NewStore(h, mergeWakeTestResolver(func(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
		if duringResolution != nil {
			duringResolution()
		}
		current := original
		current.ConversationID = "successor"
		return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: current,
			SuccessorLinks: []seam.GoalTargetSuccessor{{RolloverCommandID: "rollover", Predecessor: original, Successor: current}},
			ChainState:     "committed_successors"}, nil
	}), nil)
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal"}
	original := seam.ConversationCoordinate{ConversationID: "original", StandingAgentID: "owner", HeadID: "head"}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: "Own the merge", Target: seam.GoalTarget{StandingAgentID: "owner", Original: original}}}, op)
	if err != nil {
		t.Fatal(err)
	}
	goalID := created.GoalID
	if _, err := s.ReadMergeConflictWakeTarget(ctx, "different-principal", goalID, true); err == nil {
		t.Fatal("goal target was disclosed to the wrong principal")
	}
	duringResolution = func() {
		if _, err := s.BeginGoalStop(goalID, op); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.ReadMergeConflictWakeTarget(ctx, op.PrincipalID, goalID, true)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "merge_wake_goal_stopping" {
		t.Fatalf("goal wake was not fenced by Stop in flight: %v", err)
	}
	s.EndGoalStop(goalID)
	duringResolution = func() {
		if _, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause",
			Action: seam.GoalPause, GoalID: goalID}, op); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.ReadMergeConflictWakeTarget(ctx, op.PrincipalID, goalID, true)
	if id, state, ok := seam.GoalNotActiveOf(err); !ok || id != goalID || state != seam.GoalPaused {
		t.Fatalf("goal wake was not fenced by Pause: %v", err)
	}
	duringResolution = nil
	target, err := s.ReadMergeConflictWakeTarget(ctx, op.PrincipalID, goalID, false)
	if err != nil || target.Current.ConversationID != "successor" {
		t.Fatalf("cannot reconcile past receipt while paused: %+v, %v", target, err)
	}
}
