package conversation

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalAcceptedWorkRequiresExactRetainedScopeAndCountsProviderDispatches(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-work.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "goal-budget-test")
	if err != nil {
		t.Fatal(err)
	}
	target := seam.GoalTarget{PrincipalID: endpoint.PrincipalID, StandingAgentID: route.Target.StandingAgentID,
		Original: route.Target, Current: route.Target, SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}
	createdAt := time.Now().UTC().Add(-time.Minute)
	query := seam.GoalAcceptedWorkQuery{GoalID: "goal", PrincipalID: endpoint.PrincipalID, Target: target, CreatedAt: createdAt}
	history, err := s.ReadGoalAcceptedWork(ctx, query)
	if err != nil || !history.Complete || history.AcceptedOperationCount != 0 {
		t.Fatalf("fresh exact target should prove zero accepted work: %+v %v", history, err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	acceptedAt := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		"provider-op", "provider-command", string(target.Current.ConversationID), string(target.Current.HeadID), target.Current.Generation, "{}", "{}", "{}", "accepted", 1, acceptedAt)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	history, err = s.ReadGoalAcceptedWork(ctx, query)
	if err != nil || !history.Complete || history.AcceptedOperationCount != 1 {
		t.Fatalf("provider dispatch must count as accepted work: %+v %v", history, err)
	}
	query.Target.PrincipalID = "different-principal"
	history, err = s.ReadGoalAcceptedWork(ctx, query)
	if err != nil || history.Complete {
		t.Fatalf("wrong principal must not yield complete coverage: %+v %v", history, err)
	}
}
