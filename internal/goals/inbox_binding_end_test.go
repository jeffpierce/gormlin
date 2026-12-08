package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:271. Replayed from goal d19ea4: every check-in and boot-restart continuation was bound to an
// inbox item and taken by a turn, but no admission was ever written to its decision (64 decisions), and wakes
// queued behind a turn a restart cut off were left bound forever (9 decisions).

func bindingTestGoal(t *testing.T) (*homes.Homes, *Store, seam.OpaqueID) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "wait on a run", Steps: []seam.GoalStep{{Text: "wait", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1",
		Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	return h, store, created.GoalID
}

func captureOp(t *testing.T, store *Store, goalID, op seam.OpaqueID) seam.GoalExecutionCaptureReply {
	t.Helper()
	captured, err := store.CaptureGoalExecution(context.Background(), seam.GoalExecutionCapture{OperationID: op, PrincipalID: "p1",
		StandingAgentID: "a1", ConversationID: "c1", WorkRole: "primary", ExplicitGoalID: goalID})
	if err != nil || !captured.Selected {
		t.Fatalf("capture %s: %v %+v", op, err, captured)
	}
	return captured
}

func supersededRecords(t *testing.T, store *Store, goalID, decisionID seam.OpaqueID) []seam.GoalContinuationRecoveryObservation {
	t.Helper()
	g, err := store.load(goalID)
	if err != nil {
		t.Fatal(err)
	}
	var out []seam.GoalContinuationRecoveryObservation
	for _, r := range g.body.Recovery {
		if r.DecisionID == decisionID && r.Observation.Disposition == "superseded" {
			out = append(out, r.Observation)
		}
	}
	return out
}

// A check-in's item is taken by a turn: the turn must find the control event it writes the admission from.
func TestCheckInContinuationIsAdmittedByTheTurnThatTakesIt(t *testing.T) {
	ctx := context.Background()
	_, store, goalID := bindingTestGoal(t)
	captureOp(t, store, goalID, "op0")
	parked, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryOperationID: "op0",
		OutstandingDAGRuns: []seam.GoalDAGRunObservation{{RunID: "run1", State: "running"}}})
	if err != nil || parked.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("parked boundary: %v %+v", err, parked)
	}
	checkIn, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryCommandID: "chk1", CheckIn: true})
	if err != nil || checkIn.Reason != seam.GoalBoundaryReasonCheckIn || checkIn.ContinuationCommand == "" {
		t.Fatalf("check-in boundary: %v %+v", err, checkIn)
	}
	if err := store.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goalID, DecisionID: checkIn.DecisionID, InboxItemID: "item1"}); err != nil {
		t.Fatal(err)
	}
	events, err := store.GoalControlEventsForInboxItems(ctx, []seam.OpaqueID{"item1"})
	if err != nil || len(events) != 1 || events[0].Kind != seam.GoalControlAutomaticContinuation || events[0].DecisionID != checkIn.DecisionID {
		t.Fatalf("check-in control events = %+v, %v; want one automatic continuation for %s", events, err, checkIn.DecisionID)
	}
	captured := captureOp(t, store, goalID, "op1")
	if err := store.RecordGoalContinuationAdmission(ctx, seam.GoalContinuationAdmission{GoalID: goalID, DecisionID: checkIn.DecisionID,
		GoalRevision: captured.Snapshot.GoalRevision, InboxItemID: "item1", OperationID: "op1", ReceiptID: "r1"}); err != nil {
		t.Fatal(err)
	}
	g, _ := store.load(goalID)
	if d := g.body.Decisions[decisionIndex(g, checkIn.DecisionID)]; d.Admission == nil || d.Admission.OperationID != "op1" {
		t.Fatalf("check-in decision admission = %+v, want op1", d.Admission)
	}
}

// A wake bound by one process and never taken (its turn was cut off by a restart) is recorded superseded once,
// at the next decision of the next process; a wake bound in this process is left to the path that takes it.
func TestBindingEndedWithItsProcessIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	h, before, goalID := bindingTestGoal(t)
	captureOp(t, before, goalID, "op0")
	lost, err := before.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryOperationID: "op0"})
	if err != nil || lost.ContinuationCommand == "" {
		t.Fatalf("first boundary: %v %+v", err, lost)
	}
	if err := before.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goalID, DecisionID: lost.DecisionID, InboxItemID: "lost"}); err != nil {
		t.Fatal(err)
	}
	after := NewStore(h, originalTarget{}, nil) // the next process: the item ended with the first one
	captureOp(t, after, goalID, "op1")
	live, err := after.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryOperationID: "op1"})
	if err != nil || live.ContinuationCommand == "" {
		t.Fatalf("second boundary: %v %+v", err, live)
	}
	got := supersededRecords(t, after, goalID, lost.DecisionID)
	if len(got) != 1 || got[0].CauseCode != InboxBindingEndedCauseCode {
		t.Fatalf("lost wake records = %+v, want one %s", got, InboxBindingEndedCauseCode)
	}
	if err := after.BindGoalContinuationInbox(ctx, seam.GoalContinuationInboxBinding{GoalID: goalID, DecisionID: live.DecisionID, InboxItemID: "live"}); err != nil {
		t.Fatal(err)
	}
	captureOp(t, after, goalID, "op2")
	if _, err := after.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalID, BoundaryOperationID: "op2"}); err != nil {
		t.Fatal(err)
	}
	if got := supersededRecords(t, after, goalID, live.DecisionID); len(got) != 0 {
		t.Fatalf("a wake bound in this process was recorded %+v; its own path decides it", got)
	}
	if got := supersededRecords(t, after, goalID, lost.DecisionID); len(got) != 1 {
		t.Fatalf("lost wake recorded %d times, want once", len(got))
	}
}
