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
	receipt, err := h.readRevertReceipt(task)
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
			return h.retainRevertBeforeRef(task, proposal, receipt)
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

func (h *Host) readRevertReceipt(task string) (RevertReceipt, error) {
	var receipt RevertReceipt
	var raw string
	err := h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil {
			return e
		}
		if a.Action != "revert" {
			return errors.New("review: task is not a revert")
		}
		raw = a.Receipt
		return nil
	})
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return receipt, err
	}
	return receipt, receipt.Snapshot.Verify()
}

func (h *Host) retainRevertBeforeRef(task string, proposal Proposal, receipt RevertReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil {
			return e
		}
		row, e := h.book.proposal(string(proposal.ID), "")
		if e != nil {
			return e
		}
		if a.Action != "revert" || a.State != "running" || a.ProposalID != string(proposal.ID) || row.Proposal.State != "reverting" {
			return errors.New("review: revert lost its exact admitted proposal")
		}
		h.book.setAction(a, "ref_pending", string(raw), "")
		return nil
	})
}

func (h *Host) settleRevert(task string, proposal Proposal, receipt RevertReceipt, effectErr error) {
	state, proposalState, cause := "completed", "reverted", ""
	if effectErr != nil {
		state, proposalState, cause = "interrupted", "revert_interrupted", effectErr.Error()
	}
	raw, marshalErr := json.Marshal(receipt)
	err := h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil {
			return e
		}
		row, e := h.book.proposal(string(proposal.ID), "")
		if e != nil {
			return e
		}
		// Never replace a retained recovery snapshot with an unread/corrupt zero
		// value if reading the receipt itself failed.
		if marshalErr == nil && receipt.Snapshot.Digest != "" {
			h.book.setAction(a, state, string(raw), cause)
		} else {
			h.book.setAction(a, state, "", cause)
		}
		h.book.move(row, proposalState)
		return nil
	})
	h.log.Info("review revert outcome", "module", "review", "task_id", task, "proposal_id", proposal.ID, "commit", receipt.Commit, "index_applied", receipt.IndexApplied, "working_applied", receipt.WorkingApplied, "state", state, "cause", cause, "receipt_error", err)
}
