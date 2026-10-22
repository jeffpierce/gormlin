package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Resolve only immutable revisions at or before the operation's accepted
// revision. Later pauses/resumes must never rewrite an admitted operation.
func readExecutionActivation(ctx context.Context, tx goalSnapshotReader, snapshot *seam.GoalExecutionSnapshot) error {
	var raw string
	var revision uint64
	err := tx.QueryRow(ctx, `SELECT c.receipt_json,r.revision FROM goal_revisions r
		JOIN goal_commands c ON c.command_id=r.command_id AND c.goal_id=r.goal_id
		WHERE r.goal_id=? AND r.revision<=? AND r.state='active'
		AND json_extract(c.receipt_json,'$.action') IN ('create','resume')
		AND (json_extract(c.receipt_json,'$.actor')='operator' OR
		 (json_extract(c.receipt_json,'$.actor')='primary_agent' AND
		  COALESCE(json_extract(c.receipt_json,'$.source_human_message_id'),'')<>''))
		ORDER BY r.revision DESC LIMIT 1`, string(snapshot.GoalID), snapshot.GoalRevision).Scan(&raw, &revision)
	if err == sql.ErrNoRows {
		return nil // Older incomplete provenance stays unknown, not fabricated.
	}
	if err != nil {
		return err
	}
	var receipt seam.GoalReceipt
	if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
		return err
	}
	if receipt.GoalID != snapshot.GoalID || receipt.Revision != revision || receipt.State != seam.GoalActive || receipt.ReceiptID == "" || receipt.CommandID == "" {
		return fmt.Errorf("goals: activation receipt does not match the accepted revision provenance")
	}
	snapshot.ActivationReceipt = &receipt
	return nil
}
