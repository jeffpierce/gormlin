package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the 2026-11-06 witness failure: a Jobs worker admitted after a host
// restart, for a run an agent submitted before it, was held with
// ERR-POLICY-UNAVAILABLE because the caller's operation (process memory) was
// gone. The run file's recorded goal answers it.
func TestJobsWorkerAfterRestartIsAttributedFromTheRunFile(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "ship it", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	before := NewStore(h, originalTarget{}, nil)
	created, err := before.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	source := func(origin seam.OpaqueID, goal seam.OpaqueID) *seam.DAGGoalSource {
		return &seam.DAGGoalSource{RunID: "run1", TaskID: "t1", AttemptID: "at1", WorkOriginID: origin, OperationID: "w-" + origin, PrincipalID: "p1",
			CallerOperationID: "caller-from-the-old-process", CallerToolCallID: "tc1", ParentConversationID: "c1", ParentStandingAgentID: "a1",
			RunGoalID: goal, RunGoalRevision: 1}
	}
	capture := func(s *Store, src *seam.DAGGoalSource) (seam.GoalExecutionCaptureReply, error) {
		return s.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: src.OperationID, PrincipalID: "p1", StandingAgentID: "a1",
			ConversationID: "c2", WorkRole: "delegated", DAGSource: src})
	}
	after := NewStore(h, originalTarget{}, nil) // the restarted process: no operation memory
	reply, err := capture(after, source("o1", created.GoalID))
	if err != nil || !reply.Selected || reply.Snapshot.GoalID != created.GoalID || reply.Snapshot.ParentOperationID != "caller-from-the-old-process" {
		t.Fatalf("goal-attributed run after restart: %v %+v", err, reply)
	}
	reply, err = capture(after, source("o2", ""))
	if err != nil || reply.Selected || reply.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("run that was never goal-attributed, after restart: %v %+v", err, reply)
	}
}
