package goals

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type currentReadResolver struct{ db *ledger.Ledger }

func (r currentReadResolver) ResolveGoalTarget(ctx context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	// A nested conversation-owner read must be possible: the candidate read
	// must have released its database snapshot before calling the resolver.
	tx, err := r.db.BeginRead(ctx)
	if err != nil {
		return seam.GoalTarget{}, err
	}
	defer tx.Close()
	var revision uint64
	if err := tx.QueryRow(ctx, "SELECT revision FROM goals_meta").Scan(&revision); err != nil {
		return seam.GoalTarget{}, err
	}
	current := original
	if original.ConversationID == "predecessor" {
		current.ConversationID = "current-chat"
	}
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: current, ChainState: "committed_successors"}, nil
}

func currentReadStore(t *testing.T) *Store {
	t.Helper()
	s := activationStore(t)
	tx, err := s.ledger.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range AccountingMigration().SQL {
		if _, err := tx.Exec(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s.resolver = currentReadResolver{s.ledger}
	return s
}

func seedCurrentReadGoal(t *testing.T, s *Store, id string, state seam.GoalState, conversation string) {
	t.Helper()
	ctx := context.Background()
	target, _ := json.Marshal(seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "agent", HeadID: "head"})
	spec, _ := json.Marshal(seam.GoalSpec{Objective: "retained objective", Permissions: []string{"original scope"},
		Budgets: []seam.GoalBudget{{BudgetID: "selected", Kind: seam.GoalBudgetTokens, Limit: "100", Unit: "tokens"}}})
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,revision,created_at,updated_at)
VALUES(?,'principal','agent',?,?,?,7,'2026-10-17T00:00:00Z','2026-10-17T00:00:00Z')`, id, string(target), string(spec), state); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentGoalReadSkipsHeavyHistoryAndRetainsLatestProgressAndBudget(t *testing.T) {
	s, ctx := currentReadStore(t), context.Background()
	seedCurrentReadGoal(t, s, "wanted", seam.GoalPaused, "predecessor")
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('progress-command','d','wanted','r','{}','2026-10-17T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 110; i++ {
		progress, _ := json.Marshal(seam.GoalProgress{Summary: fmt.Sprintf("%03d:%s", i, strings.Repeat("p", 2048))})
		if _, err := tx.Exec(ctx, `INSERT INTO goal_progress(goal_id,revision,command_id,progress_json,created_at) VALUES('wanted',7,'progress-command',?,'2026-10-17T00:00:00Z')`, string(progress)); err != nil {
			t.Fatal(err)
		}
	}
	for _, stamp := range []string{"2026-10-17T00:00:00Z", "2026-10-17T01:00:00Z"} {
		observation, _ := json.Marshal(seam.GoalBudgetObservation{BudgetID: "selected", State: stamp, Coverage: "unknown"})
		if _, err := tx.Exec(ctx, `INSERT INTO goal_budget_observations(goal_id,budget_id,observed_at,observation_json) VALUES('wanted','selected',?,?)`, stamp, string(observation)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	query := seam.GoalReadQuery{GoalID: "wanted", PrincipalID: "principal", Projection: seam.GoalReadCurrent}
	page, err := s.ReadGoal(ctx, query)
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("current read: %v", err)
	}
	v := page.Goals[0]
	if !v.HistoryOmitted || v.Receipts != nil || v.Accounting != nil || v.UsageMemberships != nil || len(v.Progress) != 1 || !strings.HasPrefix(v.Progress[0].Summary, "109:") || len(v.BudgetObservations) != 1 || v.BudgetObservations[0].State != "2026-10-17T01:00:00Z" || v.Spec.Permissions[0] != "original scope" {
		t.Fatal("current view loaded detail or lost current canonical facts")
	}
	query.Projection = ""
	detail, err := s.ReadGoal(ctx, query)
	if err != nil || detail.Projection != seam.GoalReadDetail || detail.Goals[0].HistoryOmitted || !detail.Goals[0].HistoryHasMore || len(detail.Goals[0].Progress) != 100 {
		t.Fatalf("legacy detailed view changed: %v", err)
	}
	leanBytes, _ := json.Marshal(page)
	heavyBytes, _ := json.Marshal(detail)
	if len(leanBytes) >= 128<<10 || len(heavyBytes) <= 128<<10 {
		t.Fatal("witnessed single-goal history expansion is not protected by current projection")
	}
}

func TestCurrentGoalReadFiltersResolvedTargetsBeforeReturnedPaging(t *testing.T) {
	s, ctx := currentReadStore(t), context.Background()
	for i := 0; i < 105; i++ {
		seedCurrentReadGoal(t, s, fmt.Sprintf("foreign-%03d", i), seam.GoalCompleted, "other-chat")
	}
	seedCurrentReadGoal(t, s, "wanted-1", seam.GoalPaused, "predecessor")
	seedCurrentReadGoal(t, s, "wanted-2", seam.GoalStopped, "predecessor")
	seedCurrentReadGoal(t, s, "wanted-done", seam.GoalCompleted, "predecessor")
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES('foreign-command','d','foreign-000','foreign-receipt','invalid history JSON','2026-10-17T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	query := seam.GoalReadQuery{PrincipalID: "principal", StandingAgentID: "agent", Projection: seam.GoalReadCurrent, ConversationID: "current-chat", Limit: 1}
	first, err := s.ReadGoal(ctx, query)
	if err != nil || len(first.Goals) != 1 || first.Goals[0].GoalID != "wanted-1" || first.NextCursor == "" {
		t.Fatalf("filtered first page: %#v, %v", first, err)
	}
	detailQuery := query
	detailQuery.Projection = seam.GoalReadDetail
	if _, err := s.ReadGoal(ctx, detailQuery); err != nil {
		t.Fatalf("detail projection loaded foreign history before target filtering: %v", err)
	}
	query.Cursor, query.ExcludeCompleted = first.NextCursor, true
	second, err := s.ReadGoal(ctx, query)
	if err != nil || len(second.Goals) != 1 || second.Goals[0].GoalID != "wanted-2" || second.NextCursor != "" {
		t.Fatalf("filtered second page: %#v, %v", second, err)
	}
	query.ConversationID, query.Cursor, query.GoalID = "", "", "foreign-000"
	exact, err := s.ReadGoal(ctx, query)
	if err != nil || len(exact.Goals) != 0 {
		t.Fatal("completed-state filter was not retained for exact-ID read")
	}
	query.ExcludeCompleted = false
	exact, err = s.ReadGoal(ctx, query)
	if err != nil || len(exact.Goals) != 1 || exact.Goals[0].GoalID != "foreign-000" {
		t.Fatal("exact-ID read lost its existing principal/standing-agent scope")
	}
}
