package goals

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type activationTargetResolver struct{}

func (activationTargetResolver) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original, ChainState: "original"}, nil
}

func activationStore(t *testing.T) *Store {
	t.Helper()
	return activationStoreAt(t, filepath.Join(t.TempDir(), "activation.db"))
}

func activationStoreAt(t *testing.T, path string) *Store {
	t.Helper()
	ctx := context.Background()
	db, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, migration := range []ledger.Migration{Migration(), SelectionLineageMigration(), DAGGoalSourceMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return NewStore(db, activationTargetResolver{}, nil)
}

func activationCaller(actor seam.GoalActor) seam.GoalCommandContext {
	return seam.GoalCommandContext{Actor: actor, PrincipalID: "principal", SourceConversationID: "chat", DirectHumanRequest: actor == seam.GoalActorOperator}
}

func applyActivation(t *testing.T, store *Store, goal seam.OpaqueID, revision uint64, action seam.GoalAction, caller seam.GoalCommandContext) seam.GoalReceipt {
	t.Helper()
	command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), GoalID: goal, GoalRevision: revision, Action: action}
	if action == seam.GoalCreate {
		command.Spec = &seam.GoalSpec{Objective: "Return the supplied operator codeword", Constraints: []string{"After blocking, wait until the operator explicitly resumes."}, Target: seam.GoalTarget{
			StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "agent", HeadID: "head"},
		}}
	}
	if action == seam.GoalBlockAction {
		command.Blocker = &seam.GoalBlocker{Kind: "required_input", Cause: "Operator codeword is missing"}
	}
	receipt, err := store.ApplyGoal(context.Background(), command, caller)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func captureActivation(t *testing.T, store *Store, goal, operation seam.OpaqueID) seam.GoalExecutionSnapshot {
	t.Helper()
	reply, err := store.CaptureGoalExecution(context.Background(), seam.GoalExecutionCapture{
		OperationID: operation, PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "chat", ExplicitGoalID: goal, WorkRole: "primary",
	})
	if err != nil || !reply.Selected {
		t.Fatalf("capture selected=%v reason=%s err=%v", reply.Selected, reply.Reason, err)
	}
	return reply.Snapshot
}

func requireActivation(t *testing.T, snapshot seam.GoalExecutionSnapshot, want seam.GoalReceipt) {
	t.Helper()
	got := snapshot.ActivationReceipt
	if got == nil || got.ReceiptID != want.ReceiptID || got.CommandID != want.CommandID || got.Revision != want.Revision || got.Actor != want.Actor || got.SourceHumanMessage != want.SourceHumanMessage {
		t.Fatalf("operation %s activation=%+v, want receipt %+v", snapshot.OperationID, got, want)
	}
}

func TestExecutionActivationResumeSurvivesLaterPauseStopAndResume(t *testing.T) {
	store := activationStore(t)
	operator := activationCaller(seam.GoalActorOperator)
	created := applyActivation(t, store, "", 0, seam.GoalCreate, operator)
	blocked := applyActivation(t, store, created.GoalID, created.Revision, seam.GoalBlockAction, activationCaller(seam.GoalActorPrimaryAgent))
	resumed := applyActivation(t, store, created.GoalID, blocked.Revision, seam.GoalResume, operator)
	accepted := captureActivation(t, store, created.GoalID, "accepted-resume")
	requireActivation(t, accepted, resumed)
	latest := resumed
	for _, action := range []seam.GoalAction{seam.GoalPause, seam.GoalResume, seam.GoalStop, seam.GoalResume} {
		latest = applyActivation(t, store, created.GoalID, latest.Revision, action, operator)
		reloaded, err := store.GoalExecutionForOperation(context.Background(), accepted.OperationID)
		if err != nil || !reloaded.Selected {
			t.Fatalf("reload after %s: %+v %v", action, reloaded, err)
		}
		if reloaded.Snapshot.GoalRevision != resumed.Revision {
			t.Fatalf("later %s rewrote accepted goal revision", action)
		}
		requireActivation(t, reloaded.Snapshot, resumed)
	}
	requireActivation(t, captureActivation(t, store, created.GoalID, "fresh-resume"), latest)

	ctx := context.Background()
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES(?,?,?,?,?,?)`,
		"child-origin", string(created.GoalID), resumed.Revision, string(accepted.OperationID), "outstanding", resumed.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	childRequest := seam.GoalExecutionCapture{OperationID: "child-operation", PrincipalID: "principal", StandingAgentID: "clock1", ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: accepted.OperationID, InheritedWorkOriginID: "child-origin"}
	child, err := store.CaptureGoalExecution(ctx, childRequest)
	if err != nil || !child.Selected {
		t.Fatalf("child capture: %+v %v", child, err)
	}
	if child.Snapshot.GoalRevision != resumed.Revision || child.Snapshot.ParentOperationID != accepted.OperationID || child.Snapshot.StandingAgentID != "agent" {
		t.Fatal("child lost its exact historical parent admission")
	}
	requireActivation(t, child.Snapshot, resumed)
	replayed, err := store.CaptureGoalExecution(ctx, childRequest)
	if err != nil || !replayed.Selected || replayed.Snapshot.StandingAgentID != "agent" {
		t.Fatalf("different-agent child replay lost goal-owner scope: %+v %v", replayed, err)
	}

	tx, err = store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES(?,?,?,?,?,?)`,
		"grandchild-origin", string(created.GoalID), resumed.Revision, "child-operation", "outstanding", resumed.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	grandchild, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "grandchild-operation", PrincipalID: "principal", StandingAgentID: "clock2", ConversationID: "grandchild-chat", WorkRole: "delegated", InheritedParentOperationID: "child-operation", InheritedWorkOriginID: "grandchild-origin"})
	if err != nil || !grandchild.Selected {
		t.Fatalf("grandchild capture: %+v %v", grandchild, err)
	}
	if grandchild.Snapshot.StandingAgentID != "agent" || grandchild.Snapshot.ParentOperationID != "child-operation" {
		t.Fatalf("nested child changed goal-owner scope or parent lineage: %+v", grandchild.Snapshot)
	}
	requireActivation(t, grandchild.Snapshot, resumed)
}

func TestDelegatedChildWithoutParentGoalSnapshotRemainsUnattributed(t *testing.T) {
	store := activationStore(t)
	ctx := context.Background()
	parent, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{
		OperationID: "ordinary-parent", PrincipalID: "principal", StandingAgentID: "agent:prime:main",
		ConversationID: "parent-chat", WorkRole: "primary",
	})
	if err != nil || parent.Selected || parent.Reason != "no_active_goal" {
		t.Fatalf("ordinary parent selection: %+v %v", parent, err)
	}
	childRequest := seam.GoalExecutionCapture{OperationID: "ordinary-child", PrincipalID: "principal", StandingAgentID: "operator77-worker",
		ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: "ordinary-parent", InheritedWorkOriginID: "ordinary-child-origin"}
	child, err := store.CaptureGoalExecution(ctx, childRequest)
	if err != nil || child.Selected || child.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("ordinary child must remain dispatchable without goal attribution: %+v %v", child, err)
	}
	if replay, replayErr := store.CaptureGoalExecution(ctx, childRequest); replayErr != nil || replay.Selected || replay.Reason != child.Reason {
		t.Fatalf("exact child replay changed its no-goal selection: %+v %v", replay, replayErr)
	}
	changedLineage := childRequest
	changedLineage.InheritedWorkOriginID = "different-origin"
	if _, replayErr := store.CaptureGoalExecution(ctx, changedLineage); replayErr == nil {
		t.Fatal("child replay accepted a different inherited work origin")
	}
	grandchildRequest := seam.GoalExecutionCapture{OperationID: "ordinary-grandchild", PrincipalID: "principal", StandingAgentID: "operator77-worker-2",
		ConversationID: "grandchild-chat", WorkRole: "delegated", InheritedParentOperationID: childRequest.OperationID, InheritedWorkOriginID: "ordinary-grandchild-origin"}
	grandchild, err := store.CaptureGoalExecution(ctx, grandchildRequest)
	if err != nil || grandchild.Selected || grandchild.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("ordinary grandchild capture: %+v %v", grandchild, err)
	}
	if replay, replayErr := store.CaptureGoalExecution(ctx, grandchildRequest); replayErr != nil || replay.Reason != grandchild.Reason {
		t.Fatalf("exact grandchild replay changed its no-goal selection: %+v %v", replay, replayErr)
	}
	unknown := childRequest
	unknown.OperationID = "child-with-unknown-parent"
	unknown.InheritedParentOperationID = "missing-parent"
	if _, err := store.CaptureGoalExecution(ctx, unknown); err == nil {
		t.Fatal("missing parent goal selection must remain an observable error")
	}
}

func TestExecutionActivationKeepsHumanToolSourceAndRejectsAgentOnlyResume(t *testing.T) {
	store := activationStore(t)
	humanTool := activationCaller(seam.GoalActorPrimaryAgent)
	humanTool.DirectHumanRequest = true
	humanTool.SourceHumanMessageID = "operator-inbox-item"
	humanTool.SourceOperationID = "operator-requested-operation"
	created := applyActivation(t, store, "", 0, seam.GoalCreate, humanTool)
	requireActivation(t, captureActivation(t, store, created.GoalID, "tool-created"), created)
	blocked := applyActivation(t, store, created.GoalID, created.Revision, seam.GoalBlockAction, activationCaller(seam.GoalActorPrimaryAgent))
	spoof := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "agent-only-resume", GoalID: created.GoalID, GoalRevision: blocked.Revision, Action: seam.GoalResume}
	if receipt, err := store.ApplyGoal(context.Background(), spoof, activationCaller(seam.GoalActorPrimaryAgent)); err == nil || receipt.ReceiptID != "" {
		t.Fatalf("agent-only resume acquired human activation: %+v %v", receipt, err)
	}
	resumed := applyActivation(t, store, created.GoalID, blocked.Revision, seam.GoalResume, humanTool)
	requireActivation(t, captureActivation(t, store, created.GoalID, "tool-resumed"), resumed)
}

func TestExecutionActivationUnknownLegacyAndForeignReceipt(t *testing.T) {
	store := activationStore(t)
	created := applyActivation(t, store, "", 0, seam.GoalCreate, activationCaller(seam.GoalActorOperator))
	ctx := context.Background()
	for _, foreign := range []bool{false, true} {
		tx, err := store.ledger.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw := `{}`
		if foreign {
			other := created
			other.GoalID = "different-goal"
			encoded, _ := json.Marshal(other)
			raw = string(encoded)
		}
		_, err = tx.Exec(ctx, `UPDATE goal_commands SET receipt_json=? WHERE command_id=?`, raw, string(created.CommandID))
		if err == nil {
			err = tx.Commit()
		}
		_ = tx.Rollback()
		if err != nil {
			t.Fatal(err)
		}
		read, err := store.ledger.BeginRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := seam.GoalExecutionSnapshot{GoalID: created.GoalID, GoalRevision: created.Revision}
		err = readExecutionActivation(ctx, read, &snapshot)
		_ = read.Close()
		if foreign && err == nil {
			t.Fatal("foreign receipt was accepted as goal activation")
		}
		if !foreign && (err != nil || snapshot.ActivationReceipt != nil) {
			t.Fatalf("legacy missing activation became a gate or invented receipt: %+v %v", snapshot, err)
		}
		if !foreign {
			legacy := captureActivation(t, store, created.GoalID, "legacy-accepted")
			if legacy.ActivationReceipt != nil {
				t.Fatal("legacy admission invented human activation provenance")
			}
			reloaded, reloadErr := store.GoalExecutionForOperation(ctx, legacy.OperationID)
			if reloadErr != nil || !reloaded.Selected || reloaded.Snapshot.ActivationReceipt != nil {
				t.Fatalf("legacy admission could not reload as unknown: %+v %v", reloaded, reloadErr)
			}
		}
	}
}
