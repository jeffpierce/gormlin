package goals

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGWorkerOriginResolutionAndPublicationSettlementAreExactAndReplayable(t *testing.T) {
	ctx := context.Background()
	store := activationStore(t)
	created := applyActivation(t, store, "", 0, seam.GoalCreate, activationCaller(seam.GoalActorOperator))
	parent := captureActivation(t, store, created.GoalID, "dag-caller-operation")
	origin := seam.OpaqueID("dag-worker-origin")
	worker := seam.GoalExecutionSnapshot{OperationID: "dag-worker-operation", GoalID: parent.GoalID, GoalRevision: parent.GoalRevision,
		PrincipalID: parent.PrincipalID, StandingAgentID: parent.StandingAgentID, ConversationID: "worker-chat", WorkRole: "delegated",
		ParentOperationID: parent.OperationID, WorkOriginID: origin, Spec: parent.Spec, CapturedAt: time.Now().UTC()}
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES(?,?,?,?, 'outstanding',?)`,
		string(origin), string(parent.GoalID), parent.GoalRevision, string(parent.OperationID), time.Now().UTC().Format(time.RFC3339Nano)); err == nil {
		err = insertDAGSnapshot(ctx, tx, worker)
	}
	if err == nil {
		err = recordDAGGoalSource(ctx, tx, worker.OperationID, seam.DAGGoalSource{RunID: "dag-run", TaskID: "dag-task", AttemptID: "dag-attempt", WorkOriginID: origin,
			OperationID: worker.OperationID, PrincipalID: worker.PrincipalID, CallerOperationID: parent.OperationID, CallerToolCallID: "jobs-call",
			CallerRequestDigest: strings.Repeat("a", 64), ParentConversationID: parent.ConversationID, ParentStandingAgentID: parent.StandingAgentID})
	}
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	captured, err := store.GoalExecutionForDAGWorkOrigin(ctx, "dag-run", origin)
	if err != nil || !captured.Selected || captured.Snapshot.OperationID != worker.OperationID || captured.Snapshot.GoalID != parent.GoalID || captured.Snapshot.GoalRevision != parent.GoalRevision {
		t.Fatalf("exact DAG worker snapshot = %+v, err=%v", captured, err)
	}
	if _, err = store.GoalExecutionForDAGWorkOrigin(ctx, "other-run", origin); err == nil {
		t.Fatal("linked worker origin resolved through another DAG run")
	}
	observed := time.Now().UTC()
	tx, err = store.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RecordGoalChildOriginOutcomeTx(ctx, tx, parent.GoalID, origin, "completed", observed); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	_ = tx.Rollback()
	if got := goalOriginState(t, store, origin); got != "outstanding" {
		t.Fatalf("rolled-back publication hook state = %q", got)
	}
	for range 2 {
		tx, err = store.ledger.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.RecordGoalChildOriginOutcomeTx(ctx, tx, parent.GoalID, origin, "completed", observed); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if got := goalOriginState(t, store, origin); got != "completed" {
		t.Fatalf("committed/replayed publication hook state = %q", got)
	}
}

func goalOriginState(t *testing.T, store *Store, origin seam.OpaqueID) string {
	t.Helper()
	tx, err := store.ledger.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var state string
	if err = tx.QueryRow(context.Background(), `SELECT state FROM goal_child_origins WHERE work_origin_id=?`, string(origin)).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}
