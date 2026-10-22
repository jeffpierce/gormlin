package goals

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordCommandContinuationFailure records a host failure after a create/resume
// receipt was saved. A replay cannot block a later explicit human resumption.
func (s *Store) RecordCommandContinuationFailure(ctx context.Context, receipt seam.GoalReceipt, cause string) error {
	if receipt.ReceiptID == "" || receipt.CommandID == "" || receipt.GoalID == "" || cause == "" {
		return fmt.Errorf("goals: saved command receipt and continuation failure required")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRow(ctx, `SELECT receipt_json FROM goal_commands WHERE command_id=? AND receipt_id=? AND goal_id=?`,
		string(receipt.CommandID), string(receipt.ReceiptID), string(receipt.GoalID)).Scan(&raw); err != nil {
		return err
	}
	var original seam.GoalReceipt
	if err = json.Unmarshal([]byte(raw), &original); err != nil {
		return err
	}
	if original.Action != seam.GoalCreate && original.Action != seam.GoalResume {
		return fmt.Errorf("goals: continuation failure requires a saved create or resume")
	}
	var recorded int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM goal_commands WHERE goal_id=? AND json_extract(receipt_json,'$.source_command_id')=? AND json_extract(receipt_json,'$.action')=?`,
		string(receipt.GoalID), string(receipt.CommandID), string(seam.GoalBoundaryAction)).Scan(&recorded); err != nil {
		return err
	}
	var state seam.GoalState
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT state,revision FROM goals WHERE goal_id=?`, string(receipt.GoalID)).Scan(&state, &revision); err != nil {
		return err
	}
	if recorded != 0 || state != seam.GoalActive {
		return tx.Commit()
	}
	at := time.Now().UTC()
	blocker := &seam.GoalBlocker{Kind: "continuation_failed", Cause: cause}
	observation := seam.GoalContinuationObservation{GoalID: receipt.GoalID, GoalRevision: revision, BoundaryCommandID: receipt.CommandID, ObservedAt: at}
	decision := seam.GoalContinuationDecision{GoalID: receipt.GoalID, GoalRevision: revision, RecordedAt: at}
	if err = s.recordBoundaryState(ctx, tx, observation, decision, seam.GoalBlocked, blocker); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Warn("goal command continuation failed", "module", "goals", "goal_id", receipt.GoalID,
		"command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID, "state", seam.GoalBlocked, "cause_type", "continuation_failed")
	return nil
}
