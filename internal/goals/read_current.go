package goals

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) loadCurrentGoalView(ctx context.Context, tx *ledger.ReadTx, row goalRow) (seam.GoalView, error) {
	view, err := goalViewCore(row)
	if err != nil {
		return seam.GoalView{}, err
	}
	// Nil history arrays are deliberately unread, not an assertion that no
	// history exists. Detailed reads retain their existing HistoryHasMore flag.
	view.HistoryOmitted = true
	var raw string
	err = tx.QueryRow(ctx, `SELECT progress_json FROM goal_progress WHERE goal_id=? ORDER BY sequence DESC LIMIT 1`, row.id).Scan(&raw)
	if err != nil && err != sql.ErrNoRows {
		return seam.GoalView{}, err
	}
	if err == nil {
		var progress seam.GoalProgress
		if err := json.Unmarshal([]byte(raw), &progress); err != nil {
			return seam.GoalView{}, err
		}
		view.Progress = append(view.Progress, progress)
	}
	if len(view.Spec.Budgets) == 0 {
		return view, nil
	}
	budgets, err := json.Marshal(view.Spec.Budgets)
	if err != nil {
		return seam.GoalView{}, err
	}
	rows, err := tx.Query(ctx, `SELECT observation_json FROM goal_budget_observations b
WHERE goal_id=? AND budget_id IN (SELECT json_extract(value,'$.budget_id') FROM json_each(?))
AND observed_at=(SELECT MAX(observed_at) FROM goal_budget_observations WHERE goal_id=b.goal_id AND budget_id=b.budget_id)
ORDER BY budget_id`, row.id, string(budgets))
	if err != nil {
		return seam.GoalView{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var observation seam.GoalBudgetObservation
		if err := rows.Scan(&raw); err != nil {
			return seam.GoalView{}, err
		}
		if err := json.Unmarshal([]byte(raw), &observation); err != nil {
			return seam.GoalView{}, err
		}
		view.BudgetObservations = append(view.BudgetObservations, observation)
	}
	return view, rows.Err()
}
