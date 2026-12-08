package goals

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Continuation is not stopped by an arbitrary count of unchanged turns.
func TestContinuationsDoNotStopAtAnArbitraryCount(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p1"}
	spec := seam.GoalSpec{Objective: "wait for a file", Steps: []seam.GoalStep{{Text: "wait", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	goalID, n := created.GoalID, 0
	revision := func() uint64 {
		page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goalID, PrincipalID: "p1", Limit: 1, Projection: seam.GoalReadCurrent})
		if err != nil || len(page.Goals) != 1 {
			t.Fatalf("read goal: %v", err)
		}
		return page.Goals[0].Revision
	}
	boundary := func(op, command seam.OpaqueID) seam.GoalContinuationDecision {
		t.Helper()
		d, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryOperationID: op, BoundaryCommandID: command})
		if err != nil {
			t.Fatalf("boundary: %v", err)
		}
		return d
	}
	// turn admits one continuation turn under d; report runs in it before its boundary.
	turn := func(d seam.GoalContinuationDecision, report func(op seam.OpaqueID)) seam.GoalContinuationDecision {
		t.Helper()
		n++
		op, item := seam.OpaqueID(fmt.Sprintf("op%d", n)), seam.OpaqueID(fmt.Sprintf("item%d", n))
		if err := store.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goalID, DecisionID: d.DecisionID, InboxItemID: item}); err != nil {
			t.Fatalf("bind %s: %v", item, err)
		}
		captured, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: op, PrincipalID: "p1", StandingAgentID: "a1",
			ConversationID: "c1", WorkRole: "primary", ExplicitGoalID: goalID})
		if err != nil || !captured.Selected {
			t.Fatalf("capture %s: %v %+v", op, err, captured)
		}
		if err := store.RecordGoalContinuationAdmission(ctx, seam.GoalContinuationAdmission{GoalID: goalID, DecisionID: d.DecisionID,
			GoalRevision: captured.Snapshot.GoalRevision, InboxItemID: item, OperationID: op, ReceiptID: seam.NewOpaqueID()}); err != nil {
			t.Fatalf("admit %s: %v", op, err)
		}
		if report != nil {
			report(op)
		}
		return boundary(op, "")
	}
	progress := func(updates ...seam.GoalStepUpdate) func(seam.OpaqueID) {
		return func(op seam.OpaqueID) {
			caller := agent
			caller.SourceOperationID = op
			if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalProgressAction,
				GoalID: goalID, GoalRevision: revision(), Progress: &seam.GoalProgress{Summary: "checked again", StepUpdates: updates}}, caller); err != nil {
				t.Fatalf("progress in %s: %v", op, err)
			}
		}
	}
	if _, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op0", PrincipalID: "p1", StandingAgentID: "a1",
		ConversationID: "c1", WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	d := boundary("op0", "")
	// A step status change is progress; it is not one of the three.
	if d = turn(d, progress(seam.GoalStepUpdate{Step: 1, Status: seam.GoalStepInProgress})); d.ContinuationCommand == "" {
		t.Fatalf("a turn that changed a step: %s %s, want a continuation", d.Outcome, d.Reason)
	}
	// A summary-only report must not impose an arbitrary continuation cap.
	for i := 0; i < 5; i++ {
		if d = turn(d, progress()); d.ContinuationCommand == "" {
			t.Fatalf("turn %d: %s %s, want continued work", i, d.Outcome, d.Reason)
		}
	}
}
