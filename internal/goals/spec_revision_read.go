package goals

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalSpecRevision reads the exact canonical bytes retained when this
// revision was accepted. It does not substitute the current specification.
func (s *Store) ReadGoalSpecRevision(ctx context.Context, principal, goal seam.OpaqueID, revision uint64) (seam.GoalSpecRevision, error) {
	if s == nil || s.ledger == nil || principal == "" || goal == "" || revision == 0 {
		return seam.GoalSpecRevision{}, fmt.Errorf("goals: exact principal, goal, and revision required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalSpecRevision{}, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, `SELECT r.spec_json FROM goal_revisions r JOIN goals g ON g.goal_id=r.goal_id WHERE g.goal_id=? AND g.principal_id=? AND r.revision=?`,
		string(goal), string(principal), revision).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return seam.GoalSpecRevision{}, fmt.Errorf("goals: exact specification revision is unavailable")
		}
		return seam.GoalSpecRevision{}, err
	}
	var spec seam.GoalSpec
	if err = json.Unmarshal([]byte(raw), &spec); err != nil {
		return seam.GoalSpecRevision{}, fmt.Errorf("goals: retained specification is invalid: %w", err)
	}
	digest := sha256.Sum256([]byte(raw))
	normalizeSpecContent(&spec)
	return seam.GoalSpecRevision{GoalID: goal, Revision: revision, SpecDigest: hex.EncodeToString(digest[:]), Spec: spec}, nil
}

var _ seam.GoalSpecRevisionReader = (*Store)(nil)
