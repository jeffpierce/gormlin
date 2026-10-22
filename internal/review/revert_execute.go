package review

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

func (h *Host) executeRevert(task string, proposal Proposal) {
	if proposal.RunSet != nil {
		h.executeRunRevert(task, proposal)
		return
	}
	ctx, cancel := context.WithTimeout(h.ctx, 3*time.Minute)
	defer cancel()
	receipt, err := h.readRevertReceipt(ctx, task)
	if err == nil {
		coAuthors := h.currentCoAuthors()
		h.logLandingAttribution(task, proposal, coAuthors)
		var landing LandingReceipt
		landing, err = landWithCheckAttributed(ctx, inverseProposal(proposal, receipt), func(ctx context.Context) error {
			ref, err := gitText(ctx, receipt.Snapshot.Repository, "symbolic-ref", "--quiet", "HEAD")
			if err != nil || ref != receipt.Ref {
				return errors.New("review: checked-out branch changed before revert")
			}
			return checkInverseCurrent(ctx, receipt.Snapshot)
		}, coAuthors, func(landing LandingReceipt) error {
			receipt.LandingReceipt = landing
			return h.retainRevertBeforeRef(ctx, task, proposal, receipt)
		})
		if landing.Ref != "" {
			receipt.LandingReceipt = landing
		}
		if err == nil {
			observation, finishErr := FinishRevert(ctx, proposal, receipt)
			err = finishErr
			if err == nil && observation.State != "reverted" {
				err = errors.New(observation.Reason)
			}
			receipt.WorkingApplied = err == nil
		}
	}
	h.settleRevert(task, proposal, receipt, err)
}

func (h *Host) readRevertReceipt(ctx context.Context, task string) (RevertReceipt, error) {
	var receipt RevertReceipt
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return receipt, err
	}
	defer tx.Close()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE task_id=? AND action='revert'`, task).Scan(&raw); err != nil {
		return receipt, err
	}
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return receipt, err
	}
	return receipt, receipt.Snapshot.Verify()
}

func (h *Host) retainRevertBeforeRef(ctx context.Context, task string, proposal Proposal, receipt RevertReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE review_actions SET state='ref_pending',receipt_json=?,updated_at=? WHERE task_id=? AND action='revert' AND state='running' AND proposal_id IN (SELECT proposal_id FROM review_proposals WHERE proposal_id=? AND state='reverting')`, string(raw), time.Now().UTC().Format(time.RFC3339Nano), task, string(proposal.ID))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("review: revert lost its exact admitted proposal")
	}
	return tx.Commit()
}

func (h *Host) settleRevert(task string, proposal Proposal, receipt RevertReceipt, effectErr error) {
	state, proposalState, cause := "completed", "reverted", ""
	if effectErr != nil {
		state, proposalState, cause = "uncertain", "revert_uncertain", effectErr.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, marshalErr := json.Marshal(receipt)
	tx, err := h.ledger.BeginWrite(ctx)
	if err == nil {
		defer tx.Rollback()
		// Never replace a retained recovery snapshot with an unread/corrupt zero
		// value if reading the receipt itself failed.
		if marshalErr == nil && receipt.Snapshot.Digest != "" {
			_, err = tx.Exec(ctx, `UPDATE review_actions SET state=?,receipt_json=?,error=?,updated_at=? WHERE task_id=?`, state, string(raw), cause, time.Now().UTC().Format(time.RFC3339Nano), task)
		} else {
			_, err = tx.Exec(ctx, `UPDATE review_actions SET state=?,error=? WHERE task_id=?`, state, cause, task)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=?`, proposalState, string(proposal.ID))
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	h.log.Info("review revert outcome", "module", "review", "task_id", task, "proposal_id", proposal.ID, "commit", receipt.Commit, "index_applied", receipt.IndexApplied, "working_applied", receipt.WorkingApplied, "state", state, "cause", cause, "receipt_error", err)
}
