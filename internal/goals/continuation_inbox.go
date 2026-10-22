package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BindGoalContinuationInbox(ctx context.Context, binding seam.GoalContinuationInboxBinding) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.BindGoalContinuationInboxTx(ctx, tx, binding); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) BindGoalContinuationInboxTx(ctx context.Context, tx *ledger.WriteTx, binding seam.GoalContinuationInboxBinding) error {
	if binding.GoalID == "" || binding.DecisionID == "" || binding.InboxItemID == "" {
		return fmt.Errorf("goals: exact goal continuation and inbox item are required")
	}
	if tx == nil || !tx.BelongsTo(s.ledger) {
		return fmt.Errorf("goals: continuation binding transaction belongs to another ledger")
	}
	var err error
	var raw string
	if err = tx.QueryRow(ctx, `SELECT decision_json FROM goal_continuation_decisions WHERE decision_id=? AND goal_id=?`, string(binding.DecisionID), string(binding.GoalID)).Scan(&raw); err != nil {
		return err
	}
	var decision seam.GoalContinuationDecision
	if err = json.Unmarshal([]byte(raw), &decision); err != nil {
		return err
	}
	if decision.Outcome != seam.GoalBoundaryContinueReady || decision.ContinuationCommand == "" {
		return fmt.Errorf("goals: only an admitted continuation decision can own a new inbox item")
	}
	if decision.InboxBinding != nil {
		if *decision.InboxBinding == binding {
			return nil
		}
		return fmt.Errorf("goals: continuation decision already has a different inbox item")
	}
	var state seam.GoalState
	if err = tx.QueryRow(ctx, `SELECT state FROM goals WHERE goal_id=?`, string(binding.GoalID)).Scan(&state); err != nil {
		return err
	}
	if state != seam.GoalActive {
		return fmt.Errorf("%w: %s", ErrContinuationInactive, state)
	}
	var otherDecision string
	err = tx.QueryRow(ctx, `SELECT decision_id FROM goal_continuation_inbox_bindings WHERE inbox_item_id=?`, string(binding.InboxItemID)).Scan(&otherDecision)
	if err == nil {
		if otherDecision == string(binding.DecisionID) {
			return nil
		}
		return fmt.Errorf("goals: inbox item is already bound to another goal decision")
	}
	if err != sql.ErrNoRows {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_continuation_inbox_bindings(inbox_item_id,decision_id,goal_id,goal_revision,continuation_command_id,created_at) VALUES(?,?,?,?,?,?)`, string(binding.InboxItemID), string(binding.DecisionID), string(binding.GoalID), decision.GoalRevision, string(decision.ContinuationCommand), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	decision.InboxBinding = &binding
	updated, _ := json.Marshal(decision)
	if _, err = tx.Exec(ctx, `UPDATE goal_continuation_decisions SET decision_json=? WHERE decision_id=?`, string(updated), string(binding.DecisionID)); err != nil {
		return err
	}
	return nil
}

func (s *Store) GoalForContinuationInboxItem(ctx context.Context, itemID seam.OpaqueID) (seam.GoalInboxAttribution, bool, error) {
	if itemID == "" {
		return seam.GoalInboxAttribution{}, false, fmt.Errorf("goals: exact inbox item id required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalInboxAttribution{}, false, err
	}
	defer tx.Close()
	var result seam.GoalInboxAttribution
	var goal, decision, command string
	err = tx.QueryRow(ctx, `SELECT goal_id,decision_id,goal_revision,continuation_command_id,inbox_item_id FROM goal_continuation_inbox_bindings WHERE inbox_item_id=?`, string(itemID)).Scan(&goal, &decision, &result.CausalGoalRevision, &command, &result.InboxItemID)
	if err == sql.ErrNoRows {
		return seam.GoalInboxAttribution{}, false, nil
	}
	if err != nil {
		return seam.GoalInboxAttribution{}, false, err
	}
	result.GoalID = seam.OpaqueID(goal)
	result.DecisionID = seam.OpaqueID(decision)
	result.ContinuationCommandID = seam.OpaqueID(command)
	return result, true, nil
}

func (s *Store) ListPendingGoalContinuationInboxes(ctx context.Context, principal, standing seam.OpaqueID, limit int) ([]seam.GoalContinuationInboxBinding, error) {
	if principal == "" || standing == "" {
		return nil, fmt.Errorf("goals: exact principal and standing-agent scope required")
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("goals: pending continuation page must be 1..100")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT b.goal_id,b.decision_id,b.inbox_item_id FROM goal_continuation_inbox_bindings b JOIN goals g ON g.goal_id=b.goal_id JOIN goal_continuation_decisions d ON d.decision_id=b.decision_id WHERE g.principal_id=? AND g.standing_agent_id=? AND json_extract(d.decision_json,'$.admission') IS NULL ORDER BY b.created_at,b.inbox_item_id LIMIT ?`, string(principal), string(standing), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.GoalContinuationInboxBinding{}
	for rows.Next() {
		var b seam.GoalContinuationInboxBinding
		if err = rows.Scan(&b.GoalID, &b.DecisionID, &b.InboxItemID); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
