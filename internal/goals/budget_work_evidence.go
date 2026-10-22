package goals

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GoalWorkEvidence is a scalar completeness check over the goal authority's
// own retained execution and attribution rows. It carries no transcript data.
type GoalWorkEvidence struct {
	CreatedAt           time.Time
	Snapshots           uint64
	Memberships         uint64
	Unallocated         uint64
	ChildOrigins        uint64
	AttributionRepairs  uint64
	CompletionSnapshots uint64
	Selections          uint64
}

func (s *Store) ReadGoalWorkEvidence(ctx context.Context, principal, goal seam.OpaqueID) (GoalWorkEvidence, error) {
	var out GoalWorkEvidence
	if s == nil || s.ledger == nil || principal == "" || goal == "" {
		return out, fmt.Errorf("goals: exact work evidence scope required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var owner, created string
	if err = tx.QueryRow(ctx, `SELECT principal_id,created_at FROM goals WHERE goal_id=?`, string(goal)).Scan(&owner, &created); err != nil {
		return out, err
	}
	if owner != string(principal) {
		return out, fmt.Errorf("goals: work evidence principal mismatch")
	}
	if out.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return out, fmt.Errorf("goals: creation timestamp is invalid")
	}
	counts := []struct {
		table string
		into  *uint64
	}{
		{"goal_operation_snapshots", &out.Snapshots},
		{"goal_usage_memberships", &out.Memberships},
		{"goal_usage_unallocated", &out.Unallocated},
		{"goal_child_origins", &out.ChildOrigins},
		{"goal_usage_attribution_repairs", &out.AttributionRepairs},
		{"goal_completion_accounting_snapshots", &out.CompletionSnapshots},
	}
	for _, item := range counts {
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM "+item.table+" WHERE goal_id=?", string(goal)).Scan(item.into); err != nil {
			return GoalWorkEvidence{}, fmt.Errorf("goals: read %s evidence: %w", item.table, err)
		}
	}
	rows, err := tx.Query(ctx, `SELECT explicit_goal_id,explicit_goal_ids_json FROM goal_operation_selections WHERE principal_id=?`, string(principal))
	if err != nil {
		return GoalWorkEvidence{}, fmt.Errorf("goals: read selection evidence: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var single, raw string
		if err = rows.Scan(&single, &raw); err != nil {
			return GoalWorkEvidence{}, err
		}
		if single == string(goal) {
			out.Selections++
			continue
		}
		var selected []seam.OpaqueID
		if err = json.Unmarshal([]byte(raw), &selected); err != nil {
			return GoalWorkEvidence{}, fmt.Errorf("goals: selection evidence is invalid")
		}
		for _, id := range selected {
			if id == goal {
				out.Selections++
				break
			}
		}
	}
	if err = rows.Err(); err != nil {
		return GoalWorkEvidence{}, err
	}
	return out, nil
}
