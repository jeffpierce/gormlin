package goals

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The host clock stepped back between a decision and the operator's Resume
// (witness join514997eb-1903, goal-move): the older decision carried the later
// time and Resume was refused, blocking the goal. Order is goal revision.
func TestResumeOrdersDecisionsByRevisionWhenClockStepsBack(t *testing.T) {
	ctx := context.Background()
	s, caller, created := clockTestGoal(t)
	// Decision written, then the clock steps back a minute before the Resume.
	before, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "turn-1",
		ObservedAt: time.Now().UTC().Add(time.Minute)})
	if err != nil || before.ContinuationCommand == "" {
		t.Fatalf("decision: %+v %v", before, err)
	}
	resumed, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume,
		GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if !before.RecordedAt.After(resumed.CreatedAt) {
		t.Fatalf("setup: decision %s should be stamped after resume %s", before.RecordedAt, resumed.CreatedAt)
	}
	candidate, err := s.ResumeRecoveryCandidate(ctx, "p", resumed)
	if err != nil || candidate == nil || candidate.DecisionID != before.DecisionID {
		t.Fatalf("resume refused across a clock step: %+v %v", candidate, err)
	}
	// The Resume's own boundary must start a continuation, not read as overtaken.
	own, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryCommandID: "resume"})
	if err != nil || own.Outcome != seam.GoalBoundaryContinueReady || own.ContinuationCommand == "" {
		t.Fatalf("resume boundary: %+v %v", own, err)
	}
}

// The reverse: a decision made after the Resume but stamped earlier still
// owns the next step. The Resume joins it (no second turn) and is not a failure.
func TestResumeJoinsLaterDecisionStampedEarlier(t *testing.T) {
	ctx := context.Background()
	s, caller, created := clockTestGoal(t)
	resumed, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume,
		GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "turn-1",
		ObservedAt: resumed.CreatedAt.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ResumeRecoveryCandidate(ctx, "p", resumed); !errors.Is(err, ErrContinuationInactive) || d != nil {
		t.Fatalf("later decision should own the next step: %+v %v", d, err)
	}
	if d, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryCommandID: "resume"}); !errors.Is(err, ErrContinuationInactive) {
		t.Fatalf("resume boundary should be overtaken: %+v %v", d, err)
	}
}

func clockTestGoal(t *testing.T) (*Store, seam.GoalCommandContext, seam.GoalReceipt) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: "a", Original: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}}}
	created, err := s.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	return s, caller, created
}
