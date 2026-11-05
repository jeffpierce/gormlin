package goals

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the witnessed 2026-11-04 cost loop: continuation turns that only
// re-polled ran back to back at model speed. Three continuation turns in a row
// that change nothing block the goal with the cause; a step change resets the
// count, and an operator resume starts a fresh one.
func TestContinuationsThatChangeNothingBlockTheGoalAtTheBound(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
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
	// A summary-only progress report changes the revision but nothing else.
	for i := 1; i < maxNoProgressContinuations; i++ {
		if d = turn(d, progress()); d.ContinuationCommand == "" {
			t.Fatalf("no-progress turn %d: %s %s, want a continuation below the bound", i, d.Outcome, d.Reason)
		}
	}
	d = turn(d, progress())
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goalID, PrincipalID: "p1", Limit: 1, Projection: seam.GoalReadCurrent})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: %v", err)
	}
	view := page.Goals[0]
	if d.ContinuationCommand != "" || d.Reason != noProgressBlockerKind || view.State != seam.GoalBlocked || view.Blocker == nil || view.Blocker.Kind != noProgressBlockerKind {
		t.Fatalf("turn %d without progress: %s %s continuation=%q state=%s blocker=%+v, want blocked no_progress", maxNoProgressContinuations,
			d.Outcome, d.Reason, d.ContinuationCommand, view.State, view.Blocker)
	}
	resumed, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume1", Action: seam.GoalResume,
		GoalID: goalID, GoalRevision: view.Revision}, operator)
	if err != nil || resumed.State != seam.GoalActive {
		t.Fatalf("resume a no_progress goal: %v %+v", err, resumed)
	}
	if d = boundary("", resumed.CommandID); d.ContinuationCommand == "" {
		t.Fatalf("resume boundary: %s %s, want a continuation", d.Outcome, d.Reason)
	}
	if d = turn(d, nil); d.ContinuationCommand == "" {
		t.Fatalf("first turn after resume: %s %s, want the count started fresh", d.Outcome, d.Reason)
	}
}
