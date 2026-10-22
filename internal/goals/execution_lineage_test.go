package goals

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNoGoalSelectionLineageSurvivesColdRead(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lineage.db")
	store := activationStoreAt(t, path)
	parent, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "cold-parent", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "parent-chat", WorkRole: "primary"})
	if err != nil || parent.Selected || parent.Reason != "no_active_goal" {
		t.Fatalf("parent selection: %+v %v", parent, err)
	}
	childRequest := seam.GoalExecutionCapture{OperationID: "cold-child", PrincipalID: "principal", StandingAgentID: "worker", ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: "cold-parent", InheritedWorkOriginID: "cold-child-origin"}
	child, err := store.CaptureGoalExecution(ctx, childRequest)
	if err != nil || child.Selected || child.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("child selection: %+v %v", child, err)
	}
	if err = store.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedLedger, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopenedLedger.Close() })
	reopened := NewStore(reopenedLedger, activationTargetResolver{}, nil)
	grandchildRequest := seam.GoalExecutionCapture{OperationID: "cold-grandchild", PrincipalID: "principal", StandingAgentID: "worker-2", ConversationID: "grandchild-chat", WorkRole: "delegated", InheritedParentOperationID: childRequest.OperationID, InheritedWorkOriginID: "cold-grandchild-origin"}
	grandchild, err := reopened.CaptureGoalExecution(ctx, grandchildRequest)
	if err != nil || grandchild.Selected || grandchild.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("grandchild after cold read: %+v %v", grandchild, err)
	}
	if replay, replayErr := reopened.CaptureGoalExecution(ctx, grandchildRequest); replayErr != nil || replay.Reason != grandchild.Reason {
		t.Fatalf("grandchild replay after cold read: %+v %v", replay, replayErr)
	}
}

func TestSelectedGoalInheritanceStillUsesExactGoalOrigin(t *testing.T) {
	store := activationStore(t)
	ctx := context.Background()
	created := applyActivation(t, store, "", 0, seam.GoalCreate, activationCaller(seam.GoalActorOperator))
	parent := captureActivation(t, store, created.GoalID, "lineage-selected-parent")
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES(?,?,?,?,?,?)`, "lineage-selected-origin", string(created.GoalID), parent.GoalRevision, string(parent.OperationID), "outstanding", parent.CapturedAt.Format(time.RFC3339Nano))
	if err == nil {
		err = tx.Commit()
	}
	_ = tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	request := seam.GoalExecutionCapture{OperationID: "lineage-selected-child", PrincipalID: "principal", StandingAgentID: "worker", ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: parent.OperationID, InheritedWorkOriginID: "lineage-selected-origin"}
	child, err := store.CaptureGoalExecution(ctx, request)
	if err != nil || !child.Selected || child.Snapshot.GoalID != created.GoalID || child.Snapshot.ParentOperationID != parent.OperationID {
		t.Fatalf("selected goal inheritance changed: %+v %v", child, err)
	}
	request.InheritedWorkOriginID = "other-origin"
	if _, err = store.CaptureGoalExecution(ctx, request); err == nil {
		t.Fatal("selected goal inheritance accepted a different work origin")
	}
}
