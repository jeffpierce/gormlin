package goalruntime

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMatchingInboxInterruptRequiresExactCancelledPrimaryTarget(t *testing.T) {
	items := []seam.InboxItem{
		{ItemID: "matched", State: "pending", InterruptOperationID: "primary"},
		{ItemID: "other-target", State: "pending", InterruptOperationID: "replacement"},
		{ItemID: "delivered", State: "delivered", InterruptOperationID: "primary"},
	}
	if got := matchingInboxInterruptItems(items, "primary", seam.OutcomeCancelled, seam.CodeCancelled); !reflect.DeepEqual(got, []seam.OpaqueID{"matched"}) {
		t.Fatalf("exact cancelled target match = %v", got)
	}
	for _, test := range []struct {
		outcome seam.Outcome
		code    seam.Code
	}{
		{seam.OutcomeUncertain, seam.CodeCancelled},
		{seam.OutcomeCancelled, seam.CodeProviderRejected},
		{seam.OutcomeCompleted, seam.CodeCancelled},
	} {
		if got := matchingInboxInterruptItems(items, "primary", test.outcome, test.code); len(got) != 0 {
			t.Fatalf("non-cancelled evidence matched interrupt: outcome=%s code=%s ids=%v", test.outcome, test.code, got)
		}
	}
}

func TestInterruptItemEvidenceIsBoundedAndReproducible(t *testing.T) {
	ids := make([]seam.OpaqueID, 12)
	for i := range ids {
		ids[i] = seam.OpaqueID(string(rune('a' + i)))
	}
	sample, omitted, digest := interruptItemEvidence(ids)
	_, _, repeated := interruptItemEvidence(ids)
	if len(sample) != interruptItemLogSampleLimit || omitted != len(ids)-interruptItemLogSampleLimit || digest == "" || digest != repeated {
		t.Fatalf("unexpected bounded evidence sample=%v omitted=%d digest=%s", sample, omitted, digest)
	}
}

type interruptTargetResolver struct{}

func (interruptTargetResolver) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original,
		Current: original, ChainState: "current"}, nil
}

type interruptPendingStore struct{ items []seam.InboxItem }

func applyGoalMigrations(t *testing.T, ctx context.Context, db *ledger.Ledger, migrations ...ledger.Migration) {
	t.Helper()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, migration := range migrations {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func (s interruptPendingStore) OpenMessageWorkProducer(context.Context, context.Context, seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, seam.Accepted, error) {
	return nil, seam.WorkProducerIdentity{}, seam.Accepted{}, nil
}

func (s interruptPendingStore) AdmitWake(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand, ...conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	return seam.WakeAdmission{}, nil
}

func (s interruptPendingStore) ListPendingInboxForConversation(context.Context, seam.OpaqueID, seam.OpaqueID) ([]seam.InboxItem, error) {
	return s.items, nil
}

func TestCancelledPrimaryWithExactSendNowIntentJoinsInboxAndKeepsActiveGoal(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-interrupt.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applyGoalSchema(t, ctx, db)
	applyGoalMigrations(t, ctx, db, goals.RecoveryMigration())
	seedStopGoal(t, ctx, db)
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE goals SET original_target_json='{"conversation_id":"main","standing_agent_id":"agent"}' WHERE goal_id='goal'`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE goal_child_origins SET state='completed' WHERE goal_id='goal'`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	runtime := New(goals.NewStore(db, interruptTargetResolver{}, nil), nil)
	store := interruptPendingStore{items: []seam.InboxItem{{ItemID: "pending", State: "pending", InterruptOperationID: "primary-active"}}}
	snapshot := seam.GoalExecutionSnapshot{GoalID: "goal", GoalRevision: 1, PrincipalID: "principal", StandingAgentID: "agent",
		ConversationID: "main", OperationID: "primary-active", WorkRole: "primary"}
	if err := runtime.ObserveTerminal(ctx, ctx, store, snapshot, seam.SendCommand{ConversationID: "main"},
		seam.BindingCoordinate{}, seam.WorkBindingIntent{}, nil, 0, seam.OutcomeCancelled, seam.CodeCancelled); err != nil {
		t.Fatal(err)
	}
	view, err := runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Limit: 1})
	if err != nil || len(view.Goals) != 1 {
		t.Fatalf("read goal: count=%d err=%v", len(view.Goals), err)
	}
	if view.Goals[0].State != seam.GoalActive || view.Goals[0].Blocker != nil || len(view.Goals[0].Continuations) != 1 {
		t.Fatalf("exact send-now evidence did not join active goal to inbox: state=%s blocker=%+v decisions=%+v", view.Goals[0].State, view.Goals[0].Blocker, view.Goals[0].Continuations)
	}
	decision := view.Goals[0].Continuations[0]
	if decision.Outcome != seam.GoalBoundaryJoinInbox || !reflect.DeepEqual(decision.ExistingInboxItems, []seam.OpaqueID{"pending"}) {
		t.Fatalf("goal did not join exact pending item: %+v", decision)
	}
}
