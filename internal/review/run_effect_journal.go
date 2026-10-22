package review

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

func (h *Host) saveRunEffects(ctx context.Context, task string, proposal Proposal, receipt RunEffectReceipt) error {
	if err := receipt.verify(proposal); err != nil {
		return err
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE review_actions SET receipt_json=?,updated_at=? WHERE task_id=? AND state IN('running','ref_pending','reconciling','repairing_index','repairing_revert')
	 AND proposal_id IN(SELECT proposal_id FROM review_proposals WHERE proposal_id=? AND origin_kind='run_review_set' AND state IN('landing','reverting','uncertain','failed','partially_landed','revert_uncertain','partially_reverted'))`,
		string(raw), time.Now().UTC().Format(time.RFC3339Nano), task, proposal.ID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("review: whole-run effect lost its exact admitted action")
	}
	return tx.Commit()
}

func (h *Host) settleRunEffects(task string, proposal Proposal, receipt RunEffectReceipt, reverting bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := receipt.verify(proposal); err != nil {
		return err
	}
	state, next := runEffectState(receipt, reverting)
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `UPDATE review_actions SET state=?,receipt_json=?,error='',updated_at=? WHERE task_id=? AND proposal_id=?`,
		state, string(raw), time.Now().UTC().Format(time.RFC3339Nano), task, proposal.ID)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=?`, next, proposal.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	h.log.InfoContext(ctx, "whole-run review effect settled", "module", "review", "task_id", task, "proposal_id", proposal.ID, "state", next, "repositories", len(receipt.Repositories), "receipt_error", err)
	return err
}

func (h *Host) readRunEffects(ctx context.Context, proposal Proposal, action string) (RunEffectReceipt, error) {
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return RunEffectReceipt{}, err
	}
	defer tx.Close()
	var raw string
	if action == "approve" {
		err = tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('approve','reconcile','repair_index') ORDER BY created_at DESC,task_id DESC LIMIT 1`, proposal.ID).Scan(&raw)
	} else {
		err = tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('revert','reconcile_revert','repair_revert') ORDER BY created_at DESC,task_id DESC LIMIT 1`, proposal.ID).Scan(&raw)
	}
	if err != nil {
		return RunEffectReceipt{}, err
	}
	return decodeRunEffects(raw, proposal)
}

func (h *Host) readRunEffectTask(ctx context.Context, task string, proposal Proposal) (RunEffectReceipt, error) {
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return RunEffectReceipt{}, err
	}
	defer tx.Close()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE task_id=? AND proposal_id=?`, task, proposal.ID).Scan(&raw); err != nil {
		return RunEffectReceipt{}, err
	}
	return decodeRunEffects(raw, proposal)
}
