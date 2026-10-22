package goals

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGUIJobsNoGoalSourceSurvivesColdRead(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dag-goal-source.db")
	store := activationStoreAt(t, path)
	source := seam.DAGGoalSource{RunID: "cold-run", TaskID: "cold-task", AttemptID: "cold-attempt", WorkOriginID: "cold-dag-origin", OperationID: "cold-dag-worker", PrincipalID: "principal", ParentConversationID: "chat", ParentStandingAgentID: "agent"}
	request := seam.GoalExecutionCapture{OperationID: source.OperationID, PrincipalID: "principal", StandingAgentID: "worker", ConversationID: "worker-chat", WorkRole: "delegated", DAGSource: &source}
	if got, err := store.CaptureGoalExecution(ctx, request); err != nil || got.Reason != "dag_run_without_agent_caller" {
		t.Fatalf("initial GUI worker capture: %+v %v", got, err)
	}
	if err := store.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	recovered := NewStore(reopened, activationTargetResolver{}, nil)
	if got, err := recovered.CaptureGoalExecution(ctx, request); err != nil || got.Reason != "dag_run_without_agent_caller" {
		t.Fatalf("GUI worker replay after cold read: %+v %v", got, err)
	}
	child := seam.GoalExecutionCapture{OperationID: "cold-child", PrincipalID: "principal", StandingAgentID: "worker-2", ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: source.OperationID, InheritedWorkOriginID: "cold-child-origin"}
	if got, err := recovered.CaptureGoalExecution(ctx, child); err != nil || got.Reason != "inherited_parent_not_goal_attributed" {
		t.Fatalf("nested child after cold read: %+v %v", got, err)
	}
}

func TestDAGGoalSourceCarriesSelectedCallerAndNestedChild(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	created := applyActivation(t, store, "", 0, seam.GoalCreate, activationCaller(seam.GoalActorOperator))
	parent := captureActivation(t, store, created.GoalID, "dag-selected-parent")
	source := seam.DAGGoalSource{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "dag-origin", OperationID: "dag-worker",
		PrincipalID: "principal", CallerOperationID: parent.OperationID, CallerToolCallID: "dag-submit", CallerRequestDigest: strings.Repeat("0", 64),
		ParentConversationID: "chat", ParentStandingAgentID: "agent"}
	request := seam.GoalExecutionCapture{OperationID: source.OperationID, PrincipalID: source.PrincipalID, StandingAgentID: "worker", ConversationID: "worker-chat", WorkRole: "delegated", DAGSource: &source}
	worker, err := store.CaptureGoalExecution(ctx, request)
	if err != nil || !worker.Selected || worker.Snapshot.GoalID != created.GoalID || worker.Snapshot.ParentOperationID != parent.OperationID || worker.Snapshot.WorkOriginID != source.WorkOriginID {
		t.Fatalf("selected DAG worker capture: %+v %v", worker, err)
	}
	grandchild := seam.GoalExecutionCapture{OperationID: "dag-grandchild", PrincipalID: "principal", StandingAgentID: "worker-2", ConversationID: "grandchild-chat", WorkRole: "delegated", InheritedParentOperationID: source.OperationID, InheritedWorkOriginID: "grandchild-origin"}
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.LinkGoalChildOriginTx(ctx, tx, source.OperationID, grandchild.InheritedWorkOriginID)
	if err == nil {
		err = tx.Commit()
	}
	_ = tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.CaptureGoalExecution(ctx, grandchild); err != nil || !got.Selected || got.Snapshot.GoalID != created.GoalID {
		t.Fatalf("selected DAG descendant: %+v %v", got, err)
	}
	if _, err = store.CaptureGoalExecution(ctx, request); err != nil {
		t.Fatalf("selected DAG replay: %v", err)
	}
	for _, mismatch := range []struct {
		name string
		edit func(*seam.DAGGoalSource)
	}{
		{name: "operation", edit: func(s *seam.DAGGoalSource) { s.OperationID = "another-operation" }},
		{name: "principal", edit: func(s *seam.DAGGoalSource) { s.PrincipalID = "another-principal" }},
	} {
		t.Run("source replay "+mismatch.name, func(t *testing.T) {
			changed := source
			mismatch.edit(&changed)
			replay := request
			replay.DAGSource = &changed
			if _, replayErr := store.CaptureGoalExecution(ctx, replay); replayErr == nil {
				t.Fatalf("DAG source replay accepted mismatched %s", mismatch.name)
			}
		})
	}
	source.AttemptID = "different-attempt"
	request.DAGSource = &source
	if _, err = store.CaptureGoalExecution(ctx, request); err == nil {
		t.Fatal("DAG replay accepted a different attempt")
	}
}

func TestDAGNoGoalAndGUILineageSurviveNestedCapture(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	unknown := seam.DAGGoalSource{RunID: "unknown-run", TaskID: "unknown-task", AttemptID: "unknown-attempt", WorkOriginID: "unknown-origin", OperationID: "unknown-worker", PrincipalID: "principal", CallerOperationID: "missing-caller", CallerToolCallID: "dag-submit", CallerRequestDigest: strings.Repeat("0", 64), ParentConversationID: "chat", ParentStandingAgentID: "agent"}
	if _, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: unknown.OperationID, PrincipalID: "principal", StandingAgentID: "worker", ConversationID: "worker-chat", WorkRole: "delegated", DAGSource: &unknown}); err == nil {
		t.Fatal("DAG caller without durable goal selection was silently classified as no-goal")
	}
	parent, err := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "no-goal-parent", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "chat", WorkRole: "primary"})
	if err != nil || parent.Reason != "no_active_goal" {
		t.Fatalf("parent selection: %+v %v", parent, err)
	}
	for _, tc := range []struct {
		name                 string
		caller               seam.OpaqueID
		call, digest, reason string
	}{
		{name: "agent caller", caller: "no-goal-parent", call: "dag-submit", digest: strings.Repeat("0", 64), reason: "inherited_parent_not_goal_attributed"},
		{name: "GUI caller", reason: "dag_run_without_agent_caller"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := seam.DAGGoalSource{RunID: seam.OpaqueID("run-" + tc.name), TaskID: "task-" + seam.OpaqueID(tc.name), AttemptID: "attempt-" + seam.OpaqueID(tc.name), WorkOriginID: "origin-" + seam.OpaqueID(tc.name), OperationID: "worker-" + seam.OpaqueID(tc.name), PrincipalID: "principal", CallerOperationID: tc.caller, CallerToolCallID: seam.OpaqueID(tc.call), CallerRequestDigest: tc.digest, ParentConversationID: "chat", ParentStandingAgentID: "agent"}
			request := seam.GoalExecutionCapture{OperationID: source.OperationID, PrincipalID: "principal", StandingAgentID: "worker", ConversationID: "worker-chat", WorkRole: "delegated", DAGSource: &source}
			got, err := store.CaptureGoalExecution(ctx, request)
			if err != nil || got.Selected || got.Reason != tc.reason {
				t.Fatalf("DAG worker selection: %+v %v", got, err)
			}
			grandchild := seam.GoalExecutionCapture{OperationID: "grandchild-" + seam.OpaqueID(tc.name), PrincipalID: "principal", StandingAgentID: "worker-2", ConversationID: "child-chat", WorkRole: "delegated", InheritedParentOperationID: source.OperationID, InheritedWorkOriginID: "child-origin-" + seam.OpaqueID(tc.name)}
			if nested, err := store.CaptureGoalExecution(ctx, grandchild); err != nil || nested.Reason != "inherited_parent_not_goal_attributed" {
				t.Fatalf("nested no-goal capture: %+v %v", nested, err)
			}
			if tc.name == "GUI caller" {
				nestedSource := seam.DAGGoalSource{RunID: "nested-run", TaskID: "nested-task", AttemptID: "nested-attempt", WorkOriginID: "nested-dag-origin", OperationID: "nested-worker", PrincipalID: "principal", CallerOperationID: source.OperationID, CallerToolCallID: "nested-submit", CallerRequestDigest: strings.Repeat("1", 64), ParentConversationID: "worker-chat", ParentStandingAgentID: "worker"}
				nestedDAG, nestedErr := store.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: nestedSource.OperationID, PrincipalID: "principal", StandingAgentID: "worker-3", ConversationID: "nested-worker-chat", WorkRole: "delegated", DAGSource: &nestedSource})
				if nestedErr != nil || nestedDAG.Selected || nestedDAG.Reason != "inherited_parent_not_goal_attributed" {
					t.Fatalf("nested GUI-origin DAG capture: %+v %v", nestedDAG, nestedErr)
				}
			}
			if _, err = store.CaptureGoalExecution(ctx, request); err != nil {
				t.Fatalf("DAG source replay: %v", err)
			}
		})
	}
}
