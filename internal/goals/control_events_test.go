package goals

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumedControlJoinsExistingInboxAndSurvivesLaterPause(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	operator := activationCaller(seam.GoalActorOperator)
	created := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	paused := applyActivation(t, store, created.GoalID, created.Revision, seam.GoalPause, operator)
	resumed := applyActivation(t, store, created.GoalID, paused.Revision, seam.GoalResume, operator)
	decision := seam.GoalContinuationDecision{
		DecisionID: "resume-join-decision", GoalID: created.GoalID, GoalRevision: resumed.Revision,
		BoundaryCommandID: resumed.CommandID, Outcome: seam.GoalBoundaryJoinInbox,
		ExistingInboxItems: []seam.OpaqueID{"pending-human", "pending-child"},
		Target: seam.GoalTarget{PrincipalID: "principal", StandingAgentID: "agent",
			Original:   seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent"},
			Current:    seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent"},
			ChainState: "original", SuccessorLinks: []seam.GoalTargetSuccessor{}},
		RecordedAt: time.Now().UTC(),
	}
	encoded, err := json.Marshal(decision)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_continuation_decisions(decision_id,goal_id,goal_revision,boundary_operation_id,request_digest,decision_json,created_at) VALUES(?,?,?,?,?,?,?)`,
		string(decision.DecisionID), string(decision.GoalID), decision.GoalRevision, "command:"+string(resumed.CommandID), "fixture", string(encoded), decision.RecordedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	admission := seam.GoalContinuationAdmission{GoalID: created.GoalID, DecisionID: decision.DecisionID,
		GoalRevision: resumed.Revision, InboxItemID: "pending-child", OperationID: "joined-operation", ReceiptID: resumed.ReceiptID}
	if err = store.RecordGoalContinuationAdmission(ctx, admission); err != nil {
		t.Fatalf("record existing-inbox admission: %v", err)
	}
	if _, err = store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "later-pause",
		GoalID: created.GoalID, GoalRevision: resumed.Revision, Action: seam.GoalPause}, operator); err != nil {
		t.Fatal(err)
	}
	events, err := store.GoalControlEventsForInboxItems(ctx, []seam.OpaqueID{"pending-human"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != seam.GoalControlResumed || events[0].CommandReceipt == nil ||
		events[0].CommandReceipt.ReceiptID != resumed.ReceiptID || events[0].GoalRevision != resumed.Revision ||
		len(events[0].InboxItemIDs) != 2 || events[0].InboxItemIDs[1] != "pending-child" {
		t.Fatalf("joined event lost receipt or exact inbox batch: %+v", events)
	}
	byOperation, err := store.GoalControlEventsForOperations(ctx, []seam.OpaqueID{"joined-operation"})
	if err != nil || len(byOperation["joined-operation"]) != 1 || byOperation["joined-operation"][0].Kind != seam.GoalControlResumed {
		t.Fatalf("joined operation events=%+v err=%v", byOperation, err)
	}
}

func TestCoalescedGoalsAdmitNewWakeAndExistingJoinWithoutSnapshot(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	operator := activationCaller(seam.GoalActorOperator)
	first := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	second := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	firstDecision, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{
		GoalID: first.GoalID, BoundaryOperationID: "completed-parent", ObservedAt: time.Now().UTC(),
	})
	if err != nil || firstDecision.Outcome != seam.GoalBoundaryContinueReady {
		t.Fatalf("first continuation=%+v err=%v", firstDecision, err)
	}
	firstBinding := seam.GoalContinuationInboxBinding{GoalID: first.GoalID, DecisionID: firstDecision.DecisionID, InboxItemID: "one-next-turn"}
	if err = store.BindGoalContinuationInbox(ctx, firstBinding); err != nil {
		t.Fatal(err)
	}
	secondDecision, err := store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{
		GoalID: second.GoalID, BoundaryOperationID: "completed-parent", PendingInboxItemIDs: []seam.OpaqueID{"one-next-turn"}, ObservedAt: time.Now().UTC(),
	})
	if err != nil || secondDecision.Outcome != seam.GoalBoundaryJoinInbox {
		t.Fatalf("second continuation=%+v err=%v", secondDecision, err)
	}
	capture, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{
		OperationID: "coalesced-operation", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "chat",
		WorkRole: "primary", AmbiguousExplicitGoalIDs: []seam.OpaqueID{first.GoalID, second.GoalID},
	})
	if err != nil || capture.Selected || capture.Reason != "multiple_active_goals" {
		t.Fatalf("ambiguous selection=%+v err=%v", capture, err)
	}
	early, err := store.GoalControlEventsForInboxItems(ctx, []seam.OpaqueID{"one-next-turn"})
	if err != nil || len(early) != 2 {
		t.Fatalf("pre-admission inbox events=%+v err=%v", early, err)
	}
	for _, event := range early {
		if event.Kind != seam.GoalControlAutomaticContinuation || event.CommandReceipt != nil || event.Admission != nil || event.BoundaryOperationID != "completed-parent" {
			t.Fatalf("automatic event claimed command authority or admission: %+v", event)
		}
	}
	beforeAdmission, err := store.GoalControlEventsForOperations(ctx, []seam.OpaqueID{"coalesced-operation"})
	if err != nil || len(beforeAdmission["coalesced-operation"]) != 0 {
		t.Fatalf("unadmitted operation lookup=%+v err=%v", beforeAdmission, err)
	}
	for _, decision := range []seam.GoalContinuationDecision{firstDecision, secondDecision} {
		admission := seam.GoalContinuationAdmission{GoalID: decision.GoalID, DecisionID: decision.DecisionID,
			GoalRevision: decision.GoalRevision, InboxItemID: "one-next-turn", OperationID: "coalesced-operation", ReceiptID: "turn-receipt"}
		if err = store.RecordGoalContinuationAdmission(ctx, admission); err != nil {
			t.Fatalf("admit goal %s: %v", decision.GoalID, err)
		}
		if err = store.RecordGoalContinuationAdmission(ctx, admission); err != nil {
			t.Fatalf("replay admission for goal %s: %v", decision.GoalID, err)
		}
	}
	byOperation, err := store.GoalControlEventsForOperations(ctx, []seam.OpaqueID{"coalesced-operation", "coalesced-operation"})
	if err != nil || len(byOperation["coalesced-operation"]) != 2 {
		t.Fatalf("coalesced operation events=%+v err=%v", byOperation, err)
	}
	bySingle, err := store.GoalControlEventsForOperation(ctx, "coalesced-operation")
	if err != nil || len(bySingle) != 2 {
		t.Fatalf("single operation reader=%+v err=%v", bySingle, err)
	}
	empty, err := store.GoalControlEventsForInboxItems(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty inbox read=%+v err=%v", empty, err)
	}
	var memberships int
	read, err := store.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = read.QueryRow(ctx, `SELECT count(*) FROM goal_usage_memberships`).Scan(&memberships); err != nil {
		t.Fatal(err)
	}
	read.Close()
	if memberships != 0 {
		t.Fatalf("coalesced selection fabricated %d usage memberships", memberships)
	}
}

func TestResumeAdmissionSupersededByPauseLeavesActiveSiblingAndSavedReplay(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	operator := activationCaller(seam.GoalActorOperator)
	first := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	second := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	firstPause := applyActivation(t, store, first.GoalID, first.Revision, seam.GoalPause, operator)
	firstResume := applyActivation(t, store, first.GoalID, firstPause.Revision, seam.GoalResume, operator)
	secondPause := applyActivation(t, store, second.GoalID, second.Revision, seam.GoalPause, operator)
	secondResume := applyActivation(t, store, second.GoalID, secondPause.Revision, seam.GoalResume, operator)
	firstDecision := resumeJoinDecision(t, store, first.GoalID, firstResume.CommandID)
	secondDecision := resumeJoinDecision(t, store, second.GoalID, secondResume.CommandID)
	if capture, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{
		OperationID: "mixed-resume-operation", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "chat",
		WorkRole: "primary", AmbiguousExplicitGoalIDs: []seam.OpaqueID{first.GoalID, second.GoalID},
	}); err != nil || capture.Reason != "multiple_active_goals" || capture.Selected {
		t.Fatalf("multi-goal capture=%+v err=%v", capture, err)
	}
	_ = applyActivation(t, store, first.GoalID, firstResume.Revision, seam.GoalPause, operator)
	firstAdmission := resumeJoinAdmission(firstDecision, firstResume, first.GoalID)
	if err := store.RecordGoalContinuationAdmission(ctx, firstAdmission); err != nil {
		t.Fatalf("superseded resume should not block ordinary dispatch: %v", err)
	}
	beforeSibling, err := store.GoalControlEventsForOperation(ctx, "mixed-resume-operation")
	if err != nil || len(beforeSibling) != 0 {
		t.Fatalf("paused goal was admitted as current control: %+v err=%v", beforeSibling, err)
	}
	secondAdmission := resumeJoinAdmission(secondDecision, secondResume, second.GoalID)
	if err = store.RecordGoalContinuationAdmission(ctx, secondAdmission); err != nil {
		t.Fatalf("active sibling admission: %v", err)
	}
	_ = applyActivation(t, store, second.GoalID, secondResume.Revision, seam.GoalPause, operator)
	if err = store.RecordGoalContinuationAdmission(ctx, secondAdmission); err != nil {
		t.Fatalf("exact admitted replay after pause: %v", err)
	}
	events, err := store.GoalControlEventsForOperation(ctx, "mixed-resume-operation")
	if err != nil || len(events) != 1 || events[0].GoalID != second.GoalID || events[0].Kind != seam.GoalControlResumed {
		t.Fatalf("operation retained wrong control history: %+v err=%v", events, err)
	}
}

func resumeJoinDecision(t *testing.T, store *Store, goalID, commandID seam.OpaqueID) seam.GoalContinuationDecision {
	t.Helper()
	decision, err := store.EvaluateGoalBoundary(context.Background(), seam.GoalContinuationObservation{
		GoalID: goalID, BoundaryCommandID: commandID, PendingInboxItemIDs: []seam.OpaqueID{"mixed-inbox"}, ObservedAt: time.Now().UTC(),
	})
	if err != nil || decision.Outcome != seam.GoalBoundaryJoinInbox {
		t.Fatalf("resume boundary=%+v err=%v", decision, err)
	}
	return decision
}

func resumeJoinAdmission(decision seam.GoalContinuationDecision, receipt seam.GoalReceipt, goalID seam.OpaqueID) seam.GoalContinuationAdmission {
	return seam.GoalContinuationAdmission{GoalID: goalID, DecisionID: decision.DecisionID, GoalRevision: decision.GoalRevision,
		InboxItemID: "mixed-inbox", OperationID: "mixed-resume-operation", ReceiptID: receipt.ReceiptID}
}
