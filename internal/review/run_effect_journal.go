package review

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

func (h *Host) saveRunEffects(ctx context.Context, task string, proposal Proposal, receipt RunEffectReceipt) error {
	if err := receipt.verify(proposal); err != nil {
		return err
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	runStates := []string{"landing", "reverting", "interrupted", "failed", "partially_landed", "revert_interrupted", "partially_reverted"}
	actionStates := []string{"running", "ref_pending", "reconciling", "repairing_index", "repairing_revert"}
	return h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil {
			return errors.New("review: whole-run effect lost its exact admitted action")
		}
		row, e := h.book.proposal(a.ProposalID, "")
		if e != nil || !slices.Contains(actionStates, a.State) || row.OriginKind != "run_review_set" || !slices.Contains(runStates, row.Proposal.State) {
			return errors.New("review: whole-run effect lost its exact admitted action")
		}
		h.book.setAction(a, a.State, string(raw), a.Error)
		return nil
	})
}

func (h *Host) settleRunEffects(task string, proposal Proposal, receipt RunEffectReceipt, reverting bool) error {
	if err := receipt.verify(proposal); err != nil {
		return err
	}
	state, next := runEffectState(receipt, reverting)
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	err = h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil || a.ProposalID != string(proposal.ID) {
			return errors.New("review: whole-run settlement lost its exact action")
		}
		row, e := h.book.proposal(string(proposal.ID), "")
		if e != nil {
			return e
		}
		h.book.setAction(a, state, string(raw), "")
		h.book.move(row, next)
		return nil
	})
	h.log.Info("whole-run review effect settled", "module", "review", "task_id", task, "proposal_id", proposal.ID, "state", next, "repositories", len(receipt.Repositories), "receipt_error", err)
	return err
}

func (h *Host) readRunEffects(_ context.Context, proposal Proposal, action string) (RunEffectReceipt, error) {
	kinds := []string{"revert", "reconcile_revert", "repair_revert"}
	if action == "approve" {
		kinds = []string{"approve", "reconcile", "repair_index"}
	}
	raw, err := h.latestReceipt(string(proposal.ID), "", kinds...)
	if err != nil {
		return RunEffectReceipt{}, err
	}
	return decodeRunEffects(raw, proposal)
}

func (h *Host) readRunEffectTask(_ context.Context, task string, proposal Proposal) (RunEffectReceipt, error) {
	var raw string
	err := h.book.with(func() error {
		a, e := h.book.actionByTask(task)
		if e != nil {
			return e
		}
		if a.ProposalID != string(proposal.ID) {
			return errNotFound
		}
		raw = a.Receipt
		return nil
	})
	if err != nil {
		return RunEffectReceipt{}, err
	}
	return decodeRunEffects(raw, proposal)
}
