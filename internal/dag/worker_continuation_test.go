package dag

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"testing"
)

func TestDAGGoalSourceAcceptsRecordedContinuationSuccessor(t *testing.T) {
	ctx := context.Background()
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	rollover := f.handoff(t)
	if rollover.Predecessor.HeadID == first.ConversationHeadID || rollover.Predecessor.Generation != first.ExpectedConversationGeneration+1 {
		t.Fatal("fixture did not reproduce actual closed-source head advance")
	}
	next := f.accept(t, *rollover.Successor, 2, first.OperationID, rollover.CommandID, false)
	read, err := f.l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	qualified, err := conversation.ReadQualifiedWorkInvocationTx(ctx, read, f.identity, f.child.WorkOriginID, next.OperationID)
	if err != nil || qualified.Invocation.Sequence != 2 {
		t.Fatalf("qualified successor: %+v %v", qualified, err)
	}
	if err = validateWorkerContinuationChain(ctx, f.s, read, f.child.WorkOriginID, 2, string(next.OperationID), qualified.Invocation.Command); err != nil {
		t.Fatal(err)
	}
	original, err := f.s.ReadWorkInvocation(ctx, f.p, f.child.WorkOriginID)
	if err != nil || original.Accepted.OperationID != first.OperationID || original.Sequence != 1 {
		t.Fatalf("historical original changed: %+v %v", original, err)
	}
}

func TestRecordedWorkSuccessorRequiresActualCloseoutAndBootstrap(t *testing.T) {
	ctx := context.Background()
	f := newChainFixture(t)
	first := f.accept(t, f.child.Child, 1, "", "", false)
	r := f.handoff(t)
	next := f.accept(t, *r.Successor, 2, first.OperationID, r.CommandID, false)
	for _, change := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE conversation_context_rollovers SET predecessor_json=json_set(predecessor_json,'$.head_id','foreign-head') WHERE command_id=?`, []any{r.CommandID}},
		{`UPDATE conversation_context_bootstraps SET content='foreign-bootstrap' WHERE command_id=?`, []any{r.CommandID}},
		{`UPDATE dispatch_intents SET expected_head_id='foreign-head' WHERE operation_id=?`, []any{next.OperationID}},
		{`UPDATE dispatch_intents SET origin_json=json_set(origin_json,'$.endpoint.principal_id','foreign-principal') WHERE operation_id=?`, []any{next.OperationID}},
	} {
		tx, err := f.l.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, change.sql, change.args...); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if _, err = conversation.ReadQualifiedWorkInvocationTx(ctx, tx, f.identity, f.child.WorkOriginID, next.OperationID); err == nil {
			tx.Rollback()
			t.Fatal("corrupt exact chain qualified")
		}
		tx.Rollback()
	}
}
