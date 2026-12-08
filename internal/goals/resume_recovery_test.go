package goals

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeRestoresExactDurableContinuation(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}}, Target: seam.GoalTarget{StandingAgentID: "a", Original: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	// More than a view page of prior decisions: the newest exact one is the owner.
	unlock := s.lockGoal(created.GoalID, "test")
	g, err := s.load(created.GoalID)
	if err != nil {
		unlock()
		t.Fatal(err)
	}
	for i := 0; i < 110; i++ {
		g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.OpaqueID(fmt.Sprintf("old-%d", i)), RecordedAt: time.Now().Add(-time.Minute)})
	}
	if err = s.save(g); err != nil {
		unlock()
		t.Fatal(err)
	}
	unlock()
	d, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "last-op"})
	if err != nil || d.ContinuationCommand == "" {
		t.Fatalf("decision: %+v %v", d, err)
	}
	paused, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: paused.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, originalTarget{}, nil)
	candidate, err := s.ResumeRecoveryCandidate(ctx, "p", resumed)
	if err != nil || candidate == nil || candidate.DecisionID != d.DecisionID {
		t.Fatalf("candidate: %+v %v", candidate, err)
	}
	if err := s.RestoreResumeBinding(ctx, "p", resumed, d.DecisionID, "item", d.ContinuationCommand); err != nil {
		t.Fatal(err)
	}
	if attribution, found, err := s.GoalForContinuationInboxItem(ctx, "item"); err != nil || !found || attribution.DecisionID != d.DecisionID {
		t.Fatalf("binding: %+v %v %v", attribution, found, err)
	}
	if _, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause-again", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: resumed.Revision}, caller); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreResumeBinding(ctx, "p", resumed, d.DecisionID, "item", d.ContinuationCommand); err == nil {
		t.Fatal("stale resume restored a binding")
	}
}

func TestResumeAfterOperatorStopAndPauseCanStartFreshTurn(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "continue after stop", Target: seam.GoalTarget{StandingAgentID: "a", Original: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-stop-resume", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "stopped-turn", OperatorStop: true})
	if err != nil || stopped.Outcome != seam.GoalBoundaryAwaitOperator {
		t.Fatalf("stop boundary: %+v %v", stopped, err)
	}
	paused, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause-after-stop", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume-after-stop", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: paused.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := s.ResumeRecoveryCandidate(ctx, "p", resumed)
	if err != nil || candidate != nil {
		t.Fatalf("Resume must start a fresh turn after a stopped turn: candidate=%+v err=%v", candidate, err)
	}
}
